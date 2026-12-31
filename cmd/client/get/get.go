package getcmd

import (
	"context"
	"fmt"
	"io"

	"github.com/rjbrown57/cartographer/pkg/log"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"github.com/rjbrown57/cartographer/pkg/types/client"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var (
	tags      []string
	namespace string
	watch     bool
)

// rootCmd represents the base command when called without any subcommands
var GetCmd = &cobra.Command{
	Use:   "get",
	Short: "get from cartographer server",
	Long:  `get from cartographer server`,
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

		pr := proto.NewCartographerGetRequest(nil, tags, namespace)
		// All request types are data, we will filter on tags if supplied.
		pr.Type = proto.RequestType_REQUEST_TYPE_DATA

		// https://grpc.io/docs/languages/go/basics/#server-side-streaming-rpc
		if watch {
			sr := proto.CartographerStreamGetRequest{
				Request: pr.Request,
				Type:    proto.RequestType_REQUEST_TYPE_DATA,
			}
			streamGet(c, &sr)
			return
		}

		response, err := c.Client.Get(c.Ctx, pr)
		if err != nil {
			log.Fatalf("Failed to get notes %s", err)
		}

		out, err := yaml.Marshal(response)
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

func streamGet(c *client.CartographerClient, pr *proto.CartographerStreamGetRequest) {
	ctx, cancelFunc := context.WithCancel(context.Background())
	c.Ctx = ctx

	r, err := c.Client.StreamGet(c.Ctx, pr)
	if err != nil {
		log.Fatalf("Failed to open stream to %s:%d - %s", c.Options.Address, c.Options.Port, err)
	}
	for {
		msg, err := r.Recv()
		if err != nil {
			if err == io.EOF {
				break
			}
			log.Fatalf("Error receiving message from stream: %s", err)
		}
		out, err := yaml.Marshal(msg)
		if err != nil {
			log.Fatalf("Unable to marshal message %s", err)
		}
		fmt.Printf("%s\n", out)
	}
	cancelFunc()
	log.Infof("Stream closed")
}

func init() {
	GetCmd.Flags().BoolVarP(&watch, "watch", "w", false, "Open a watch on the server based on supplied flags")
	GetCmd.Flags().StringSliceVarP(&tags, "tag", "t", nil, `Tags to query for e.g --t="k8s,oci" --ss="default"`)
	GetCmd.Flags().StringVarP(&namespace, "namespace", "n", "default", "namespace to query")
}
