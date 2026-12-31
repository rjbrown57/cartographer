package server

import (
	"context"
	"strings"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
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

// grpcBearerToken extracts the bearer credential from incoming metadata.
func grpcBearerToken(ctx context.Context) string {
	incoming, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	values, ok := incoming["authorization"]
	if !ok || len(values) == 0 {
		return ""
	}
	parts := strings.SplitN(values[0], " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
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

// grpcAuthInterceptor authenticates and authorizes gRPC mutations.
func grpcAuthInterceptor(authorizer *ui.GRPCAuthorizer) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if info.FullMethod != proto.Cartographer_Add_FullMethodName && info.FullMethod != proto.Cartographer_Delete_FullMethodName {
			return handler(ctx, request)
		}
		principal, ok := authorizer.Authenticate(grpcBearerToken(ctx))
		if !ok {
			return nil, status.Error(codes.Unauthenticated, "service authentication required")
		}
		namespace := grpcWriteNamespace(request)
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
