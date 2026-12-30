package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Andrew-Girgis/stratachisel/internal/auth"
	"github.com/Andrew-Girgis/stratachisel/internal/config"
	"github.com/Andrew-Girgis/stratachisel/internal/editor"
	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/spf13/cobra"
)

const connectionTimeout = 20 * time.Second

type checkStatus string

const (
	statusOK   checkStatus = "OK"
	statusWarn checkStatus = "WARN" // something optional is missing
	statusFail checkStatus = "FAIL" // commands will not work
)

type checkResult struct {
	Name   string      `json:"name"`
	Status checkStatus `json:"status"`
	Detail string      `json:"detail"`
}

func (a *app) doctorCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check your configuration, login and editor",
		Long:  "Check your configuration, login and editor. The exit code is 1 if a check fails.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, configCheck := checkConfig()
			checks := []checkResult{
				configCheck,
				checkWorkspace(cfg),
				checkCredentials(),
				a.checkConnection(cmd.Context()),
				checkInstalledEditors(),
				checkEditor(cfg),
			}
			failed := 0
			for _, c := range checks {
				if c.Status == statusFail {
					failed++
				}
			}

			if asJSON {
				err := printJSON(cmd.OutOrStdout(), struct {
					OK     bool          `json:"ok"`
					Checks []checkResult `json:"checks"`
				}{failed == 0, checks})
				if err != nil {
					return err
				}
			} else {
				printChecks(a.stdout(cmd), checks)
			}
			if failed > 0 {
				return fmt.Errorf("%s failed", render.Plural(failed, "check"))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

func printChecks(p *render.Printer, checks []checkResult) {
	nameWidth := 0
	for _, c := range checks {
		nameWidth = max(nameWidth, render.DisplayWidth(c.Name))
	}
	const badgeWidth = len("[WARN]")
	detailColumn := badgeWidth + nameWidth + 2*len(render.ColumnGap)
	detailWidth := 0
	if p.Width > 0 {
		detailWidth = max(p.Width-detailColumn, render.MinProseWidth)
	}
	for _, c := range checks {
		s := map[checkStatus]render.Style{statusOK: render.Green, statusWarn: render.Yellow, statusFail: render.Red}[c.Status]
		badge := "[" + string(c.Status) + "]"
		p.Printf("%s%s%s", p.Paint(s, badge), strings.Repeat(" ", badgeWidth-len(badge)), render.ColumnGap)
		p.Printf("%s%s%s", c.Name, strings.Repeat(" ", nameWidth-render.DisplayWidth(c.Name)), render.ColumnGap)
		first := true
		for line := range strings.SplitSeq(strings.TrimSpace(render.Printable(c.Detail)), "\n") {
			for _, wrapped := range render.Wrap(line, detailWidth) {
				if !first {
					p.Printf("%s", strings.Repeat(" ", detailColumn))
				}
				p.Printf("%s\n", wrapped)
				first = false
			}
		}
	}
}

// checkConfig also returns the configuration, or the defaults if it is invalid.
func checkConfig() (config.Config, checkResult) {
	c := checkResult{Name: "Config file", Status: statusOK}
	path, err := config.ConfigPath()
	if err != nil {
		c.Status, c.Detail = statusFail, err.Error()
		return config.Default(), c
	}
	c.Detail = path
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		c.Detail = fmt.Sprintf("using the defaults (%s does not exist)", path)
	}
	cfg, err := config.Load()
	if err == nil {
		_, err = defaultCodeType(cfg)
	}
	if err != nil {
		c.Status, c.Detail = statusFail, err.Error()
	}
	return cfg, c
}

func checkWorkspace(cfg config.Config) checkResult {
	c := checkResult{Name: "Workspace", Status: statusFail}
	root, err := cfg.Workspace()
	if err != nil {
		c.Detail = err.Error()
		return c
	}
	info, err := os.Stat(root)
	switch {
	case errors.Is(err, os.ErrNotExist):
		c.Status, c.Detail = statusWarn, root+" does not exist yet; create it with `stratachisel init`"
		return c
	case err != nil:
		c.Detail = err.Error()
		return c
	case !info.IsDir():
		c.Detail = root + " is not a folder"
		return c
	}
	probe, err := os.CreateTemp(root, ".stratachisel-doctor-*")
	if err != nil {
		c.Detail = fmt.Sprintf("%s is not writable: %v", root, err)
		return c
	}
	probe.Close()
	_ = os.Remove(probe.Name())
	c.Status, c.Detail = statusOK, root+" (writable)"
	return c
}

func checkCredentials() checkResult {
	c := checkResult{Name: "Login", Status: statusFail}
	store, err := auth.DefaultStore()
	if err != nil {
		c.Detail = err.Error()
		return c
	}
	creds, err := store.Load()
	switch {
	case errors.Is(err, os.ErrNotExist):
		c.Detail = "not logged in; run `stratachisel login`"
		return c
	case err != nil:
		c.Detail = err.Error()
		return c
	}

	expiry := "token does not expire"
	if !creds.ExpiresAt.IsZero() {
		expiry = "token expires " + creds.ExpiresAt.Local().Format("Jan 2, 2006 15:04")
	}
	if creds.IsExpired(0) {
		if creds.RefreshToken == "" {
			c.Detail = "the login has expired; run `stratachisel login`"
			return c
		}
		expiry = "token has expired and is renewed when needed"
	}
	c.Status, c.Detail = statusOK, fmt.Sprintf("%s (%s)", store.Path, expiry)
	if info, err := os.Stat(store.Path); err == nil && runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		c.Status, c.Detail = statusWarn, fmt.Sprintf("other users can read %s; run: chmod 600 %s", store.Path, shellQuote(filepath.Clean(store.Path)))
	}
	return c
}

func (a *app) checkConnection(ctx context.Context) checkResult {
	c := checkResult{Name: "StrataScratch", Status: statusFail}
	ctx, cancel := context.WithTimeout(ctx, connectionTimeout)
	defer cancel()
	var user *strata.User
	err := a.withClient(func(client *strata.Client) (err error) {
		user, err = client.WhoAmI(ctx)
		return err
	})
	switch {
	case errors.Is(err, auth.ErrNotLoggedIn):
		c.Status, c.Detail = statusWarn, "not checked, because you are not logged in"
	case err != nil:
		c.Detail = friendlyError(err).Error()
	default:
		c.Status, c.Detail = statusOK, fmt.Sprintf("connected as %s (%s plan)", user.Username, user.Plan.Name)
	}
	return c
}

func checkInstalledEditors() checkResult {
	found := editor.DetectInstalled()
	if len(found) == 0 {
		return checkResult{"Editors on PATH", statusWarn, "none of the common ones"}
	}
	return checkResult{"Editors on PATH", statusOK, strings.Join(found, ", ")}
}

func checkEditor(cfg config.Config) checkResult {
	spec, err := editor.Resolve("", cfg)
	if err != nil {
		return checkResult{"Default editor", statusWarn, err.Error()}
	}
	return checkResult{"Default editor", statusOK, strings.Join(append([]string{spec.Name}, spec.Args...), " ")}
}
