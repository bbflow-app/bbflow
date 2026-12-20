package client

import (
	"context"
	"errors"
	"time"

	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/protocol"
	"connectrpc.com/connect/v2"
)

// Method couples each generated request to its reply. All calls use the
// verified connection and a deadline, including calls outside the CLI.
type Method[In, Out any] func(rpc.WorkspaceServiceClient, context.Context, *In) (*Out, error)

func Call[In, Out any](t Target, method Method[In, Out], req *In) (*Out, error) {
	return CallWithin(t, method, req, 30*time.Second)
}

func CallWithin[In, Out any](t Target, method Method[In, Out], req *In, timeout time.Duration) (*Out, error) {
	saved, err := t.current()
	if err != nil {
		return nil, err
	}
	return invoke(saved, method, req, timeout)
}

func invoke[In, Out any](saved protocol.ServerInfo, method Method[In, Out], req *In, timeout time.Duration) (*Out, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c, _, release, err := service(ctx, saved)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(protocol.ProtocolHeader, saved.Protocol)
	info.RequestHeader().Set(protocol.InstanceHeader, saved.Instance)
	result, err := method(c, ctx, req)
	if err != nil {
		var ce *connect.Error
		if errors.As(err, &ce) && ce.IsRemote() && ce.Message() != "" {
			return nil, errors.New(ce.Message())
		}
		return nil, err
	}
	return result, nil
}
