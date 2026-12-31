package addcmd

import (
	"fmt"

	"github.com/rjbrown57/cartographer/pkg/log"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"github.com/rjbrown57/cartographer/pkg/types/client"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var (
	notes     []string
	tags      []string
	namespace string
	file      string
)

// rootCmd represents the base command when called without any subcommands
var AddCmd = &cobra.Command{
	Use:   "add",
	Short: "add to cartographer server",
	Long:  `add to cartographer server`,
	Run: func(cmd *cobra.Command, args []string) {

		validate()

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

		if file != "" {
			HandleConfig(c, file)
			return
		}

		r := proto.NewCartographerAddRequest(notes, tags, namespace)

		response, err := c.Client.Add(c.Ctx, r)
		if err != nil {
			log.Fatalf("Failed to Add notes %s", err)
		}

		OutputResponse(response.Response)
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

func validate() {
	// If file is unset we expect at least one of the other options to be set
	if file == "" {
		if len(notes) == 0 {
			log.Fatalf("At least one note URL must be supplied")
		}
	}
}

func init() {
	AddCmd.Flags().StringSliceVarP(&notes, "notes", "l", nil, "note URL to add to cartographer server e.g -l=https://github.com,https://gitlab.com")
	AddCmd.Flags().StringSliceVarP(&tags, "tag", "t", nil, `Tags to add to the supplied notes -t=git,k8s`)
	AddCmd.Flags().StringVarP(&namespace, "namespace", "n", "default", "namespace key")
	AddCmd.Flags().StringVarP(&file, "file", "f", "", "file config to add")

}

func HandleConfig(c *client.CartographerClient, file string) {

	config := config.NewCartographerConfig(file)

	resp, err := config.AddToBackend(c)
	if err != nil {
		log.Fatalf("Unable to add config to backend %s", err)
	}

	OutputResponse(resp)
}

func OutputResponse(r any) {
	out, err := yaml.Marshal(r)
	if err != nil {
		log.Fatalf("Unable to marshal response %s", err)
	}

	fmt.Printf("%s", out)
}
