package mcptasks

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TaskResultV1 carries the result of the original operation, without imposing
// the tools/call result shape on other legacy task-enabled operations.
type TaskResultV1 struct {
	mcp.ResultBase
	Fields map[string]any `json:"-"`
}

func (r TaskResultV1) MarshalJSON() ([]byte, error) {
	fields := maps.Clone(r.Fields)
	if fields == nil {
		fields = map[string]any{}
	}
	if r.Meta != nil {
		fields["_meta"] = r.Meta
	}
	return json.Marshal(fields)
}

func (r *TaskResultV1) UnmarshalJSON(data []byte) error {
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil {
		return fmt.Errorf("Tasks V1 result must be an object")
	}
	meta, _ := fields["_meta"].(map[string]any)
	r.Fields, r.Meta = fields, meta
	return nil
}

type ServerHandlersV1 struct {
	Get    func(context.Context, *mcp.ServerSession, GetTaskParams) (GetTaskResultV1, error)
	Result func(context.Context, *mcp.ServerSession, GetTaskParams) (TaskResultV1, error)
	List   func(context.Context, *mcp.ServerSession, ListTasksParamsV1) (ListTasksResultV1, error)
	Cancel func(context.Context, *mcp.ServerSession, CancelTaskParams) (CancelTaskResultV1, error)
}

// RegisterServerMethodsV1 installs legacy polling, blocking result retrieval,
// pagination, and cancellation. Use on a server configured for 2025-11-25;
// RegisterServerMethods uses the same method names for different V2 shapes.
// Each call keeps the handler's context, metadata, and cancellation signal.
func RegisterServerMethodsV1(server *mcp.Server, handlers ServerHandlersV1) error {
	if server == nil || handlers.Get == nil || handlers.Result == nil || handlers.List == nil || handlers.Cancel == nil {
		return fmt.Errorf("mcptasks: V1 server and all handlers are required")
	}
	if err := mcp.AddReceivingCustomMethod(server, MethodGet,
		func(ctx context.Context, session *mcp.ServerSession, params *GetTaskParams) (*GetTaskResultV1, error) {
			if err := validateV1TaskParams(MethodGet, params); err != nil {
				return nil, err
			}
			result, err := handlers.Get(ctx, session, *params)
			if err != nil {
				return nil, err
			}
			if err := ValidateWire("v1", "GetTaskResultV1Schema", result); err != nil {
				return nil, err
			}
			return &result, nil
		}); err != nil {
		return err
	}
	if err := mcp.AddReceivingCustomMethod(server, MethodResultV1,
		func(ctx context.Context, session *mcp.ServerSession, params *GetTaskParams) (*TaskResultV1, error) {
			if err := validateV1TaskParams(MethodResultV1, params); err != nil {
				return nil, err
			}
			result, err := handlers.Result(ctx, session, *params)
			if err != nil {
				return nil, err
			}
			if err := ValidateWire("v1", "TaskResultV1Schema", result); err != nil {
				return nil, err
			}
			return &result, nil
		}); err != nil {
		return err
	}
	if err := mcp.AddReceivingCustomMethod(server, MethodListV1,
		func(ctx context.Context, session *mcp.ServerSession, params *ListTasksParamsV1) (*ListTasksResultV1, error) {
			if params == nil {
				params = &ListTasksParamsV1{}
			}
			request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": MethodListV1, "params": params}
			if err := ValidateWire("v1", "ListTasksRequestV1Schema", request); err != nil {
				return nil, invalidV1Params(err)
			}
			result, err := handlers.List(ctx, session, *params)
			if err != nil {
				return nil, err
			}
			if err := ValidateWire("v1", "ListTasksResultV1Schema", result); err != nil {
				return nil, err
			}
			return &result, nil
		}); err != nil {
		return err
	}
	return mcp.AddReceivingCustomMethod(server, MethodCancel,
		func(ctx context.Context, session *mcp.ServerSession, params *CancelTaskParams) (*CancelTaskResultV1, error) {
			if params == nil {
				return nil, missingTaskParams()
			}
			if err := validateV1TaskParams(MethodCancel, &GetTaskParams{TaskID: params.TaskID, ParamsBase: params.ParamsBase}); err != nil {
				return nil, err
			}
			result, err := handlers.Cancel(ctx, session, *params)
			if err != nil {
				return nil, err
			}
			if err := ValidateWire("v1", "CancelTaskResultV1Schema", result); err != nil {
				return nil, err
			}
			return &result, nil
		})
}

func validateV1TaskParams(method string, params *GetTaskParams) error {
	if params == nil {
		return missingTaskParams()
	}
	name := map[string]string{MethodGet: "GetTaskRequestV1Schema", MethodResultV1: "GetTaskResultRequestV1Schema", MethodCancel: "CancelTaskRequestV1Schema"}[method]
	request := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}
	if err := ValidateWire("v1", name, request); err != nil {
		return invalidV1Params(err)
	}
	return nil
}

func invalidV1Params(err error) error {
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: err.Error()}
}
