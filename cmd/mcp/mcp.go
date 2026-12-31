package mcpcmd

import (
	"github.com/rjbrown57/cartographer/pkg/types/client"
	"github.com/rjbrown57/cartographer/pkg/types/mcp"
	"github.com/spf13/cobra"
)

// McpCmd starts an MCP stdio server backed by a live Cartographer gRPC server.
var McpCmd = newMCPCommand()

// newMCPCommand binds connection flags and connects the stdio streams to the MCP server.
func newMCPCommand() *cobra.Command {
	var connectionOptions client.CartographerClientOptions
	command := &cobra.Command{
		Use:   "mcp",
		Short: "Start a Cartographer MCP server over stdio",
		Long:  "Start a Cartographer MCP server over stdio for tools like Codex to query a live Cartographer instance.",
		RunE: func(cmd *cobra.Command, args []string) error {
			o := connectionOptions
			o.Ctx = cmd.Context()
			o.Token = client.ResolveServiceToken(o.Token)
			c := client.NewCartographerClient(&o)
			defer c.ClientConn.Close()

			server := mcp.NewServer(c.Ctx, c.Client, cmd.InOrStdin(), cmd.OutOrStdout())
			return server.Serve()
		},
	}
	command.Flags().IntVarP(&connectionOptions.Port, "port", "p", 8080, "port to communicate with cartographer server on")
	command.Flags().StringVarP(&connectionOptions.Address, "address", "a", "", "address of cartographer server")
	client.RegisterGRPCAuthFlags(command.Flags(), &connectionOptions)
	return command
}
