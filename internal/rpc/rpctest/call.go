package rpctest

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sonroyaalmerol/snry-ai-logic/internal/rpc"
)

func Call[R any](t testing.TB, conn *rpc.Conn, ctx context.Context, method string, params any) R {
	t.Helper()
	raw, err := conn.Call(ctx, method, params)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	var res R
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("%s: result %s: %v", method, raw, err)
	}
	return res
}

func CallRaw(t testing.TB, conn *rpc.Conn, ctx context.Context, method string, params any) string {
	t.Helper()
	raw, err := conn.Call(ctx, method, params)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return string(raw)
}

func FailCall(t testing.TB, conn *rpc.Conn, ctx context.Context, method string, params any) *rpc.Error {
	t.Helper()
	_, err := conn.Call(ctx, method, params)
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("%s: error = %v, want *rpc.Error", method, err)
	}
	return rpcErr
}
