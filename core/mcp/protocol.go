// Package mcp 实现基于纯 Go 标准库的无依赖 MCP（Model Context Protocol）引擎，
// 支持 2025-03-26 Streamable HTTP 与 stdio 桥接模式。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
)

const (
	// ProtocolVersion 为本服务端首选的 MCP 协议版本。
	ProtocolVersion = "2025-03-26"
	// LegacyProtocolVersion 为向后兼容的旧版 MCP 协议版本。
	LegacyProtocolVersion = "2024-11-05"

	// JSON-RPC 2.0 标准错误码。
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603

	// RockPan MCP 自定义业务与安全错误码。
	CodeVaultLocked      = -32001
	CodePermissionDenied = -32002
	CodeCryptForbidden   = -32003
	CodeNotAllowed       = -32004
	CodeRateLimited      = -32005
)

// RPCRequest 表示一条 JSON-RPC 2.0 请求或通知。
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// IsNotification 判断当前消息是否为无 ID 的 JSON-RPC 通知。
func (r RPCRequest) IsNotification() bool {
	return len(r.ID) == 0 || string(r.ID) == "null"
}

// RPCResponse 表示一条 JSON-RPC 2.0 响应。
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError 表示一条 JSON-RPC 2.0 错误对象，同时实现 error 接口便于 Handler 直接返回。
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("mcp[%d]: %s", e.Code, e.Message)
}

// NewRPCError 构造指定错误码与文案的 RPCError。
func NewRPCError(code int, msg string, data any) *RPCError {
	return &RPCError{
		Code:    code,
		Message: msg,
		Data:    data,
	}
}

// ToolAnnotations 描述 MCP 工具的只读/破坏性提示。
type ToolAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool `json:"openWorldHint,omitempty"`
}

// BoolPtr 返回 bool 指针，便于声明 ToolAnnotations。
func BoolPtr(v bool) *bool { return &v }

// ToolDef 描述一个对外暴露的 MCP 工具定义。
type ToolDef struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema map[string]any   `json:"inputSchema"`
	Annotations *ToolAnnotations `json:"annotations,omitempty"`
}

// ContentBlock 表示 MCP 工具返回值中的内容块。
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// ToolResult 表示 tools/call 的返回载荷。
type ToolResult struct {
	Content []ContentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

// TextResult 构造成功的纯文本 ToolResult。
func TextResult(text string) ToolResult {
	return ToolResult{
		Content: []ContentBlock{{Type: "text", Text: text}},
	}
}

// JSONResult 将任意对象序列化为易读 JSON 文本并返回成功的 ToolResult。
func JSONResult(v any) (ToolResult, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ToolResult{}, err
	}
	return TextResult(string(b)), nil
}

// ToolError 构造业务错误 ToolResult（isError=true），供模型自我纠错。
func ToolError(msg string) ToolResult {
	return ToolResult{
		Content: []ContentBlock{{Type: "text", Text: msg}},
		IsError: true,
	}
}

// ResourceDef 描述一个对外暴露的只读 MCP 资源。
type ResourceDef struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ResourceContent 表示 resources/read 返回的单条资源内容。
type ResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text"`
}

// ToolHandler 执行单次 MCP 工具调用。
// 若返回 *RPCError，引擎将其透传为 JSON-RPC 错误响应；其他 error 转为 ToolResult(isError=true)。
type ToolHandler func(ctx context.Context, args json.RawMessage) (ToolResult, error)

// ResourceHandler 读取单条只读 MCP 资源。
type ResourceHandler func(ctx context.Context, uri string) ([]ResourceContent, error)
