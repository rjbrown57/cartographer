package client

import (
	"flag"
	"io"
	"testing"

	"github.com/spf13/pflag"
)

// TestGRPCAuthFlags verifies identical service credential and TLS flags for Cobra and flag clients.
func TestGRPCAuthFlags(t *testing.T) {
	t.Setenv(ServiceTokenEnv, "environment-secret")
	for _, test := range []struct {
		name  string
		flags interface {
			GRPCAuthFlagSet
			Parse([]string) error
		}
	}{
		{"standard", flag.NewFlagSet("explorer", flag.ContinueOnError)},
		{"cobra", pflag.NewFlagSet("mcp", pflag.ContinueOnError)},
	} {
		t.Run(test.name, func(t *testing.T) {
			var options CartographerClientOptions
			RegisterGRPCAuthFlags(test.flags, &options)

			// Secrets from the environment must never appear in flag defaults/help.
			if options.Token != "" {
				t.Fatal("environment secret became a flag default")
			}
			if got := ResolveServiceToken(options.Token); got != "environment-secret" {
				t.Fatal("environment credential was not resolved")
			}
			if err := test.flags.Parse([]string{
				"--token", "flag-secret", "--tls", "--tls-server-name", "cartographer.example.com", "--tls-insecure-skip-verify",
			}); err != nil {
				t.Fatal(err)
			}
			if got := ResolveServiceToken(options.Token); got != "flag-secret" {
				t.Fatal("explicit flag did not override environment credential")
			}
			if !options.TLS || options.TLSServerName != "cartographer.example.com" || !options.TLSInsecureSkipVerify {
				t.Fatal("TLS flags were not bound to client options")
			}
		})
	}
}

// TestGRPCAuthFlagsDefault verifies that unauthenticated local clients keep their existing defaults.
func TestGRPCAuthFlagsDefault(t *testing.T) {
	t.Setenv(ServiceTokenEnv, "")
	flags := flag.NewFlagSet("explorer", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var options CartographerClientOptions
	RegisterGRPCAuthFlags(flags, &options)
	if err := flags.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if ResolveServiceToken(options.Token) != "" || options.TLS || options.TLSServerName != "" || options.TLSInsecureSkipVerify {
		t.Fatal("expected plaintext, unauthenticated local defaults")
	}
}
