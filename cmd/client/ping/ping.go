package pingcmd

import (
	"os"

	"github.com/rjbrown57/cartographer/pkg/log"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"github.com/rjbrown57/cartographer/pkg/types/client"
	"github.com/spf13/cobra"
)

// rootCmd represents the base command when called without any subcommands
var PingCmd = &cobra.Command{
	Use:   "ping",
	Short: "ping cartographer server",
	Long:  `ping cartographer server`,
	Run: func(cmd *cobra.Command, args []string) {

		addr, err := cmd.Flags().GetString("address")
		if err != nil {
			log.Fatalf("Unable to get address in cmd")
		}

		port, err := cmd.Flags().GetInt("port")
		if err != nil {
			log.Fatalf("Unable to get port in cmd")
		}

		o := client.CartographerClientOptions{
			Address:               addr,
			Port:                  port,
			Token:                 client.ResolveServiceToken(mustStringFlag(cmd, "token")),
			TLS:                   mustBoolFlag(cmd, "tls"),
			TLSInsecureSkipVerify: mustBoolFlag(cmd, "tls-insecure-skip-verify"),
			TLSServerName:         mustStringFlag(cmd, "tls-server-name"),
		}

		c := client.NewCartographerClient(&o)
		h, err := os.Hostname()
		if err != nil {
			log.Fatalf("%s", err)
		}
		pr, err := c.Client.Ping(c.Ctx, &proto.PingRequest{Name: h})
		if err != nil {
			log.Fatalf("Error sending ping %s", err)
		}
		log.Infof("%s", pr.GetMessage())
	},
}

// mustStringFlag reads an inherited client string flag.
func mustStringFlag(cmd *cobra.Command, name string) string {
	value, _ := cmd.Flags().GetString(name)
	return value
}

// mustBoolFlag reads an inherited client boolean flag.
func mustBoolFlag(cmd *cobra.Command, name string) bool {
	value, _ := cmd.Flags().GetBool(name)
	return value
}
