package mcptasks

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ServerHandlers implements the three Tasks methods over the official Go MCP
// SDK. The application owns durable task state and authorization.
type ServerHandlers struct {
	Get    func(context.Context, *mcp.ServerSession, GetTaskParams) (GetTaskResult, error)
	Update func(context.Context, *mcp.ServerSession, UpdateTaskParams) (Ack, error)
	Cancel func(context.Context, *mcp.ServerSession, CancelTaskParams) (Ack, error)
}

type getMethodParams struct {
	GetTaskParams
}

type updateMethodParams struct {
	UpdateTaskParams
}

type cancelMethodParams struct {
	CancelTaskParams
}

type getMethodResult struct {
	GetTaskResult
}

type ackMethodResult struct {
	Ack
}

// RegisterServerMethods installs the Tasks V2 methods on an MCP server. Callers
// should advertise ServerCapability only when all three handlers are available
// and the session uses MCP 2026-07-28 or later.
func RegisterServerMethods(server *mcp.Server, handlers ServerHandlers) error {
	if server == nil || handlers.Get == nil || handlers.Update == nil || handlers.Cancel == nil {
		return fmt.Errorf("mcptasks: server and all Tasks handlers are required")
	}
	if err := mcp.AddReceivingCustomMethod(server, MethodGet,
		func(ctx context.Context, session *mcp.ServerSession, params *getMethodParams) (*getMethodResult, error) {
			if params == nil {
				return nil, missingTaskParams()
			}
			if err := RequireClientCapability(map[string]any{"_meta": params.GetMeta()}); err != nil {
				return nil, err
			}
			if err := validateMethodParams(MethodGet, params.GetTaskParams); err != nil {
				return nil, err
			}
			result, err := handlers.Get(ctx, session, params.GetTaskParams)
			if err != nil {
				return nil, err
			}
			if err := validateMethodResult(result, ValidateGetTaskResult); err != nil {
				return nil, err
			}
			return &getMethodResult{GetTaskResult: result}, nil
		}); err != nil {
		return err
	}
	if err := mcp.AddReceivingCustomMethod(server, MethodUpdate,
		func(ctx context.Context, session *mcp.ServerSession, params *updateMethodParams) (*ackMethodResult, error) {
			if params == nil {
				return nil, missingTaskParams()
			}
			if err := RequireClientCapability(map[string]any{"_meta": params.GetMeta()}); err != nil {
				return nil, err
			}
			if err := validateMethodParams(MethodUpdate, params.UpdateTaskParams); err != nil {
				return nil, err
			}
			result, err := handlers.Update(ctx, session, params.UpdateTaskParams)
			if err != nil {
				return nil, err
			}
			if err := validateMethodResult(result, ValidateAck); err != nil {
				return nil, err
			}
			return &ackMethodResult{Ack: result}, nil
		}); err != nil {
		return err
	}
	return mcp.AddReceivingCustomMethod(server, MethodCancel,
		func(ctx context.Context, session *mcp.ServerSession, params *cancelMethodParams) (*ackMethodResult, error) {
			if params == nil {
				return nil, missingTaskParams()
			}
			if err := RequireClientCapability(map[string]any{"_meta": params.GetMeta()}); err != nil {
				return nil, err
			}
			if err := validateMethodParams(MethodCancel, params.CancelTaskParams); err != nil {
				return nil, err
			}
			result, err := handlers.Cancel(ctx, session, params.CancelTaskParams)
			if err != nil {
				return nil, err
			}
			if err := validateMethodResult(result, ValidateAck); err != nil {
				return nil, err
			}
			return &ackMethodResult{Ack: result}, nil
		})
}

// RequireClientCapability is the Tasks V2 per-request execution gate. It must
// be checked on every request, independently of a connection's earlier calls.
func RequireClientCapability(params any) error {
	if HasClientCapability(params) {
		return nil
	}
	data, err := json.Marshal(MissingCapabilityErrorData())
	if err != nil {
		return fmt.Errorf("encode required Tasks capability: %w", err)
	}
	return &jsonrpc.Error{Code: MissingCapabilityCode, Message: "Client must declare the Tasks extension on this request", Data: data}
}

func missingTaskParams() error {
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Tasks method params are required"}
}

func validateMethodParams(method string, value any) error {
	if issues := validateTyped(value, func(object map[string]any) []Issue {
		return ValidateTaskRequest(method, object)
	}); len(issues) > 0 {
		return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: issues[0].Message}
	}
	return nil
}

func validateMethodResult(value any, validate func(map[string]any) []Issue) error {
	if issues := validateTyped(value, validate); len(issues) > 0 {
		return fmt.Errorf("mcptasks: invalid handler result: %s", issues[0].Message)
	}
	return nil
}
