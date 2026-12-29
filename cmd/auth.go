package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/Andrew-Girgis/stratascratch-cli/internal/auth"
	"github.com/spf13/cobra"
)

var (
	flagNoBrowser bool
	flagJSON      bool
)

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate with your StrataScratch account via OAuth 2.1",
	RunE: func(cmd *cobra.Command, args []string) error {
		mgr, err := newAuthManager()
		if err != nil {
			return err
		}

		creds, err := mgr.Login(cmd.Context(), auth.LoginOptions{
			NoBrowser: flagNoBrowser,
			Timeout:   3 * time.Minute,
			OnAuthURL: func(authURL string) {
				if flagNoBrowser {
					fmt.Fprintf(os.Stderr, "Open this URL in your browser to authenticate:\n\n  %s\n\nWaiting for callback...\n", authURL)
				} else {
					fmt.Fprintf(os.Stderr, "Opening browser for StrataScratch login...\nIf it does not open automatically, visit:\n\n  %s\n\nWaiting for callback...\n", authURL)
				}
			},
		})
		if err != nil {
			return err
		}

		fmt.Fprintf(os.Stderr, "Logged in! Credentials saved to %s\n", mgr.Store.Path)
		if !creds.ExpiresAt.IsZero() {
			fmt.Fprintf(os.Stderr, "Token expires at: %s\n", creds.ExpiresAt.Format(time.RFC3339))
		}

		// Verify live connection via whoami.
		client, err := newMCPClient()
		if err != nil {
			return err
		}
		defer client.Close(context.Background())

		res, err := client.CallTool(cmd.Context(), "whoami", nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: login succeeded, but whoami check failed: %v\n", err)
			return nil
		}
		fmt.Println("\nAccount:")
		printFormattedTextOrJSON(res.Text(), res.Raw)
		return nil
	},
}

var logoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Revoke tokens and clear local StrataScratch credentials",
	RunE: func(cmd *cobra.Command, args []string) error {
		mgr, err := newAuthManager()
		if err != nil {
			return err
		}
		if err := mgr.Logout(cmd.Context()); err != nil {
			return err
		}
		fmt.Println("Logged out and cleared local credentials.")
		return nil
	},
}

var whoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "Show connected StrataScratch account and plan tier",
	RunE: func(cmd *cobra.Command, args []string) error {
		client, err := newMCPClient()
		if err != nil {
			return err
		}
		defer client.Close(context.Background())

		res, err := client.CallTool(cmd.Context(), "whoami", nil)
		if err != nil {
			return err
		}
		if flagJSON {
			printPrettyJSON(res.Raw)
			return nil
		}
		printFormattedTextOrJSON(res.Text(), res.Raw)
		return nil
	},
}

func init() {
	loginCmd.Flags().BoolVar(&flagNoBrowser, "no-browser", false, "Print the login URL without opening a browser")
	whoamiCmd.Flags().BoolVar(&flagJSON, "json", false, "Print raw MCP JSON response")

	rootCmd.AddCommand(loginCmd, logoutCmd, whoamiCmd)
}

func printPrettyJSON(raw json.RawMessage) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		fmt.Println(string(raw))
		return
	}
	fmt.Println(buf.String())
}

func printFormattedTextOrJSON(text string, raw json.RawMessage) {
	if text == "" {
		printPrettyJSON(raw)
		return
	}
	var buf bytes.Buffer
	if json.Valid([]byte(text)) && json.Indent(&buf, []byte(text), "", "  ") == nil {
		fmt.Println(buf.String())
		return
	}
	fmt.Println(text)
}
