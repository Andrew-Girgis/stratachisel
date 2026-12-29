package cmd

import (
	"fmt"
	"os"

	"github.com/Andrew-Girgis/stratachisel/internal/auth"
	"github.com/Andrew-Girgis/stratachisel/internal/mcp"
	"github.com/spf13/cobra"
)

var (
	flagEndpoint string
)

var rootCmd = &cobra.Command{
	Use:   "stratachisel",
	Short: "Practice StrataScratch problems from your terminal and editor",
	Long:  "StrataChisel is a terminal CLI & TUI for browsing, solving, running, and checking StrataScratch coding problems via StrataScratch's official MCP API.",
}

// Execute runs the root CLI command.
func Execute() error {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return err
	}
	return nil
}

func init() {
	rootCmd.PersistentFlags().StringVar(&flagEndpoint, "endpoint", auth.DefaultMCPURL, "StrataScratch MCP endpoint URL")
}

func newAuthManager() (*auth.Manager, error) {
	store, err := auth.DefaultStore()
	if err != nil {
		return nil, err
	}
	mgr := auth.NewManager(store)
	mgr.MCPURL = flagEndpoint
	return mgr, nil
}

func newMCPClient() (*mcp.Client, error) {
	mgr, err := newAuthManager()
	if err != nil {
		return nil, err
	}
	return mcp.NewClient(flagEndpoint, mgr), nil
}
