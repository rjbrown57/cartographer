package client

import "os"

// ServiceTokenEnv is the common environment variable for service credentials.
const ServiceTokenEnv = "CARTOGRAPHER_SERVICE_TOKEN"

// GRPCAuthFlagSet is implemented by both flag.FlagSet and pflag.FlagSet.
type GRPCAuthFlagSet interface {
	StringVar(p *string, name, value, usage string)
	BoolVar(p *bool, name string, value bool, usage string)
}

// RegisterGRPCAuthFlags registers consistent authentication and TLS flags for gRPC entry points.
func RegisterGRPCAuthFlags(flags GRPCAuthFlagSet, options *CartographerClientOptions) {
	// Do not use the environment value as the flag default: flag help may show it.
	flags.StringVar(&options.Token, "token", "", "service bearer credential (defaults to "+ServiceTokenEnv+")")
	flags.BoolVar(&options.TLS, "tls", false, "use TLS for gRPC")
	flags.StringVar(&options.TLSServerName, "tls-server-name", "", "TLS server name for certificate verification")
	flags.BoolVar(&options.TLSInsecureSkipVerify, "tls-insecure-skip-verify", false, "skip TLS certificate verification for development")
}

// ResolveServiceToken prefers an explicit nonempty flag, then the environment.
func ResolveServiceToken(token string) string {
	if token != "" {
		return token
	}
	return os.Getenv(ServiceTokenEnv)
}
