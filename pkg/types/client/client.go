package client

import (
	"context"
	"crypto/tls"
	"fmt"

	"github.com/rjbrown57/cartographer/pkg/log"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

type CartographerClient struct {
	Client     proto.CartographerClient
	ClientConn *grpc.ClientConn
	Ctx        context.Context
	Options    *CartographerClientOptions
}

type CartographerClientOptions struct {
	Address               string
	Port                  int
	Ctx                   context.Context
	Token                 string
	TLS                   bool
	TLSInsecureSkipVerify bool
	TLSServerName         string
}

type bearerCredentials struct{ token string }

// GetRequestMetadata supplies the bearer credential to each gRPC call.
func (c bearerCredentials) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + c.token}, nil
}

// RequireTransportSecurity permits explicit local development over plaintext while deployments use TLS.
func (c bearerCredentials) RequireTransportSecurity() bool { return false }

func (o *CartographerClientOptions) GetAddr() string {
	return fmt.Sprintf("%s:%d", o.Address, o.Port)
}

func NewCartographerClient(o *CartographerClientOptions) *CartographerClient {
	var err error

	c := CartographerClient{
		Options: o,
	}

	if o.Ctx != nil {
		c.Ctx = o.Ctx
	} else {
		c.Ctx = context.Background()
	}

	transport := credentials.TransportCredentials(insecure.NewCredentials())
	if o.TLS {
		transport = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, ServerName: o.TLSServerName, InsecureSkipVerify: o.TLSInsecureSkipVerify}) // #nosec G402 -- explicitly requested for development certificates.
	}
	options := []grpc.DialOption{grpc.WithTransportCredentials(transport)}
	if o.Token != "" {
		options = append(options, grpc.WithPerRPCCredentials(bearerCredentials{token: o.Token}))
	}
	c.ClientConn, err = grpc.NewClient(o.GetAddr(), options...)
	if err != nil {
		log.Fatalf("Unable to connect to cartographer server %s", err)
	}

	c.Client = proto.NewCartographerClient(c.ClientConn)

	return &c
}
