package server

import (
	"context"
	"strings"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"github.com/rjbrown57/cartographer/pkg/types/authn"
	"github.com/rjbrown57/cartographer/pkg/types/ui"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type grpcPrincipalKey struct{}

// grpcPrincipalFromContext returns the authenticated service for a request.
func grpcPrincipalFromContext(ctx context.Context) *ui.GRPCPrincipal {
	principal, _ := ctx.Value(grpcPrincipalKey{}).(*ui.GRPCPrincipal)
	return principal
}

// grpcBearerToken extracts a bearer credential, distinguishing an absent
// authorization header (eligible for scoped anonymous reads) from an invalid one.
func grpcBearerToken(ctx context.Context) (string, error) {
	incoming, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", nil
	}
	values, ok := incoming["authorization"]
	if !ok {
		return "", nil
	}
	if len(values) != 1 {
		return "", authn.ErrInvalidCredentials
	}
	return authn.ParseBearer(values[0])
}

// grpcWriteNamespace extracts the namespace from a mutation request.
func grpcWriteNamespace(request any) string {
	switch value := request.(type) {
	case *proto.CartographerAddRequest:
		return value.GetRequest().GetNamespace()
	case *proto.CartographerDeleteRequest:
		return value.GetNamespace()
	default:
		return ""
	}
}

// grpcAuthInterceptor authenticates data reads and enforces namespace grants for mutations.
func grpcAuthInterceptor(authorizer *ui.GRPCAuthorizer, publicReads bool) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if info.FullMethod != proto.Cartographer_Add_FullMethodName && info.FullMethod != proto.Cartographer_Delete_FullMethodName {
			if info.FullMethod == proto.Cartographer_Ping_FullMethodName || publicReads {
				return handler(ctx, request)
			}
			secret, err := grpcBearerToken(ctx)
			if err != nil {
				return nil, status.Error(codes.Unauthenticated, "read authentication required")
			}
			principal, ok := authorizer.ResolveReadPrincipalContext(ctx, secret)
			if !ok {
				return nil, status.Error(codes.Unauthenticated, "read authentication required")
			}
			get, ok := request.(*proto.CartographerGetRequest)
			if !ok || get.GetRequest() == nil {
				return nil, status.Error(codes.InvalidArgument, "read request required")
			}
			if get.GetType() == proto.RequestType_REQUEST_TYPE_NAMESPACE {
				response, err := handler(ctx, request)
				if err == nil {
					result, ok := response.(*proto.CartographerGetResponse)
					if ok && result.GetResponse() != nil {
						result.Response.Msg = authorizer.ReadableNamespaces(principal, result.Response.Msg)
					}
				}
				return response, err
			}
			namespace, err := proto.GetNamespace(get.GetRequest().GetNamespace())
			if err != nil {
				return nil, status.Error(codes.InvalidArgument, "invalid namespace")
			}
			if !authorizer.CanRead(principal, namespace) {
				if principal.Type == "anonymous" {
					return nil, status.Error(codes.Unauthenticated, "read authentication required")
				}
				return nil, status.Error(codes.PermissionDenied, "namespace read permission required")
			}
			return handler(ctx, request)
		}
		secret, err := grpcBearerToken(ctx)
		if err != nil {
			return nil, status.Error(codes.Unauthenticated, "service authentication required")
		}
		principal, ok := authorizer.AuthenticateContext(ctx, secret)
		if !ok {
			return nil, status.Error(codes.Unauthenticated, "service authentication required")
		}
		namespace := grpcWriteNamespace(request)
		if principal.Type == "service" {
			defer authorizer.LockNamespaceWrite(namespace)()
			// The service or grant may have been revoked while waiting.
			principal, ok = authorizer.AuthenticateContext(ctx, secret)
			if !ok {
				return nil, status.Error(codes.Unauthenticated, "service authentication required")
			}
		}
		if namespace == "" || !authorizer.CanWrite(principal, namespace) {
			return nil, status.Error(codes.PermissionDenied, "namespace write permission required")
		}
		response, err := handler(context.WithValue(ctx, grpcPrincipalKey{}, principal), request)
		if err == nil {
			authorizer.AuditMutation(principal, strings.TrimPrefix(strings.ToLower(info.FullMethod), "/cartographer.v1.cartographer/"), namespace)
		}
		return response, err
	}
}

// streamReadCheckKey carries a credential validator to the long-lived stream loop.
type streamReadCheckKey struct{}

func checkStreamRead(ctx context.Context) error {
	if check, ok := ctx.Value(streamReadCheckKey{}).(func() error); ok {
		return check()
	}
	return nil
}

type readAuthenticatedStream struct {
	grpc.ServerStream
	ctx                context.Context
	authorizeNamespace func(string) error
}

func (s *readAuthenticatedStream) Context() context.Context { return s.ctx }
func (s *readAuthenticatedStream) RecvMsg(message any) error {
	if err := s.ServerStream.RecvMsg(message); err != nil {
		return err
	}
	request, ok := message.(*proto.CartographerStreamGetRequest)
	if !ok || request.GetRequest() == nil {
		return status.Error(codes.InvalidArgument, "stream request required")
	}
	namespace, err := proto.GetNamespace(request.GetRequest().GetNamespace())
	if err != nil {
		return status.Error(codes.InvalidArgument, "invalid namespace")
	}
	return s.authorizeNamespace(namespace)
}
func (s *readAuthenticatedStream) SendMsg(message any) error {
	if err := checkStreamRead(s.ctx); err != nil {
		return err
	}
	return s.ServerStream.SendMsg(message)
}

// grpcReadStreamInterceptor checks the credential at connection and before every
// response. The stream loop also checks it while idle so revoked streams close.
func grpcReadStreamInterceptor(authorizer *ui.GRPCAuthorizer) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		secret, err := grpcBearerToken(stream.Context())
		if err != nil {
			return status.Error(codes.Unauthenticated, "read authentication required")
		}
		namespace := ""
		check := func() error {
			principal, ok := authorizer.ResolveReadPrincipalContext(stream.Context(), secret)
			if !ok {
				return status.Error(codes.Unauthenticated, "read authentication required")
			}
			if namespace != "" && !authorizer.CanRead(principal, namespace) {
				if principal.Type == "anonymous" {
					return status.Error(codes.Unauthenticated, "read authentication required")
				}
				return status.Error(codes.PermissionDenied, "namespace read permission required")
			}
			return nil
		}
		if err := check(); err != nil {
			return err
		}
		ctx := context.WithValue(stream.Context(), streamReadCheckKey{}, check)
		return handler(srv, &readAuthenticatedStream{ServerStream: stream, ctx: ctx, authorizeNamespace: func(ns string) error { namespace = ns; return check() }})
	}
}
