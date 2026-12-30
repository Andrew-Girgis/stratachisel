package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/spf13/cobra"
)

func (a *app) inspectToolsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "inspect-tools",
		Short: "Discover and print all live MCP tools and their schemas from StrataScratch",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.newMCPClient()
			if err != nil {
				return err
			}
			defer client.Close(context.Background())

			tools, err := client.ListTools(cmd.Context())
			if err != nil {
				return err
			}

			if asJSON {
				data, err := json.MarshalIndent(tools, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return nil
			}

			if client.ServerInfo != nil {
				fmt.Fprintf(cmd.OutOrStdout(), "Connected to %s (%s) [protocol %s]\n\n", client.ServerInfo.Name, client.ServerInfo.Version, client.ProtocolVer)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Found %d tools:\n\n", len(tools))
			for _, t := range tools {
				fmt.Fprintf(cmd.OutOrStdout(), "• %s\n", t.Name)
				if t.Description != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", strings.TrimSpace(t.Description))
				}
				if len(t.InputSchema) > 0 {
					var pretty map[string]any
					if err := json.Unmarshal(t.InputSchema, &pretty); err == nil {
						if props, ok := pretty["properties"].(map[string]any); ok && len(props) > 0 {
							reqSet := map[string]bool{}
							if reqList, ok := pretty["required"].([]any); ok {
								for _, r := range reqList {
									if s, ok := r.(string); ok {
										reqSet[s] = true
									}
								}
							}
							fmt.Fprintln(cmd.OutOrStdout(), "  Params:")
							for name, rawProp := range props {
								marker := ""
								if reqSet[name] {
									marker = " (required)"
								}
								propType := ""
								propDesc := ""
								if pm, ok := rawProp.(map[string]any); ok {
									if pt, ok := pm["type"].(string); ok {
										propType = pt
									}
									if pd, ok := pm["description"].(string); ok {
										propDesc = pd
									}
								}
								fmt.Fprintf(cmd.OutOrStdout(), "    - %s [%s]%s: %s\n", name, propType, marker, propDesc)
							}
						}
					}
				}
				fmt.Fprintln(cmd.OutOrStdout())
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output raw JSON tool definitions")
	return cmd
}

func (a *app) callCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "call <tool-name> [json-args]",
		Short: "Call any StrataScratch MCP tool directly and print its response",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			toolName := args[0]
			toolArgs := map[string]any{}
			if len(args) == 2 && strings.TrimSpace(args[1]) != "" {
				if err := json.Unmarshal([]byte(args[1]), &toolArgs); err != nil {
					return fmt.Errorf("invalid JSON arguments: %w", err)
				}
			}

			return a.withCaller(func(caller strata.ToolCaller) error {
				res, err := caller.CallTool(cmd.Context(), toolName, toolArgs)
				if err != nil {
					return err
				}
				if res.IsError {
					fmt.Fprintln(cmd.OutOrStdout(), "Tool returned isError=true:")
				}
				printFormattedTextOrJSON(cmd.OutOrStdout(), res.Text(), res.Raw)
				return nil
			})
		},
	}
}
