package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/Andrew-Girgis/stratachisel/internal/auth"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/spf13/cobra"
)

func (a *app) loginCmd() *cobra.Command {
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Authenticate with your StrataScratch account via OAuth 2.1",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			stderr := cmd.ErrOrStderr()
			mgr, err := a.newAuthManager()
			if err != nil {
				return err
			}

			creds, err := mgr.Login(cmd.Context(), auth.LoginOptions{
				NoBrowser: noBrowser,
				Timeout:   3 * time.Minute,
				OnAuthURL: func(authURL string) {
					if noBrowser {
						fmt.Fprintf(stderr, "Open this URL in your browser to authenticate:\n\n  %s\n\nWaiting for callback...\n", authURL)
					} else {
						fmt.Fprintf(stderr, "Opening browser for StrataScratch login...\nIf it does not open automatically, visit:\n\n  %s\n\nWaiting for callback...\n", authURL)
					}
				},
			})
			if err != nil {
				return err
			}

			fmt.Fprintf(stderr, "Logged in! Credentials saved to %s\n", mgr.Store.Path)
			if !creds.ExpiresAt.IsZero() {
				fmt.Fprintf(stderr, "Token expires at: %s\n", creds.ExpiresAt.Format(time.RFC3339))
			}

			// Verify the live connection.
			err = a.withCaller(func(caller strata.ToolCaller) error {
				res, err := caller.CallTool(cmd.Context(), "whoami", nil)
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "\nAccount:")
				printFormattedTextOrJSON(cmd.OutOrStdout(), res.Text(), res.Raw)
				return nil
			})
			if err != nil {
				fmt.Fprintf(stderr, "Warning: login succeeded, but whoami check failed: %v\n", err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "Print the login URL without opening a browser")
	return cmd
}

func (a *app) logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Revoke tokens and clear local StrataScratch credentials",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := a.newAuthManager()
			if err != nil {
				return err
			}
			if err := mgr.Logout(cmd.Context()); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Logged out and cleared local credentials.")
			return nil
		},
	}
}

func (a *app) whoamiCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "whoami",
		Short: "Show connected StrataScratch account and plan tier",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.withCaller(func(caller strata.ToolCaller) error {
				res, err := caller.CallTool(cmd.Context(), "whoami", nil)
				if err != nil {
					return err
				}
				if asJSON {
					printPrettyJSON(cmd.OutOrStdout(), res.Raw)
					return nil
				}
				printFormattedTextOrJSON(cmd.OutOrStdout(), res.Text(), res.Raw)
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print raw MCP JSON response")
	return cmd
}

func printPrettyJSON(w io.Writer, raw json.RawMessage) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		fmt.Fprintln(w, string(raw))
		return
	}
	fmt.Fprintln(w, buf.String())
}

func printFormattedTextOrJSON(w io.Writer, text string, raw json.RawMessage) {
	if text == "" {
		printPrettyJSON(w, raw)
		return
	}
	var buf bytes.Buffer
	if json.Valid([]byte(text)) && json.Indent(&buf, []byte(text), "", "  ") == nil {
		fmt.Fprintln(w, buf.String())
		return
	}
	fmt.Fprintln(w, text)
}
