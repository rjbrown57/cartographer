package deletecmd

import (
	"fmt"

	"github.com/rjbrown57/cartographer/pkg/log"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"github.com/rjbrown57/cartographer/pkg/types/client"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var (
	ids       []string
	namespace string
)

// rootCmd represents the base command when called without any subcommands
var DeleteCmd = &cobra.Command{
	Use:   "delete",
	Short: "delete from cartographer server",
	Long:  `delete from cartographer server. Can be supplied with one to many keys`,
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
		if err != nil {
			log.Fatalf("%s", err)
		}

		r, err := c.Client.Delete(c.Ctx, proto.NewCartographerDeleteRequest(ids, namespace))
		if err != nil {
			log.Fatalf("Failed to Delete data %s", err)
		}

		out, err := yaml.Marshal(r)
		if err != nil {
			log.Fatalf("Unable to marshal response %s", err)
		}

		fmt.Printf("%s", out)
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

func init() {
	DeleteCmd.Flags().StringSliceVarP(&ids, "ids", "i", nil, "data points to delete from cartographer server e.g -i=https://github.com,https://gitlab.com,-i=1234567890(an id)")
	DeleteCmd.Flags().StringVarP(&namespace, "namespace", "n", "default", "namespace key")
}
