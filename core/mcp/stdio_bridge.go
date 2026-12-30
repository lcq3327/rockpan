package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const defaultStdioMaxLineBytes = 2 * 1024 * 1024

// StdioBridgeConfig 配置 stdio 到 Streamable HTTP MCP 端点的透明桥接器。
type StdioBridgeConfig struct {
	EndpointURL  string
	AuthKey      string
	Client       *http.Client
	MaxLineBytes int
	Stdin        io.Reader
	Stdout       io.Writer
	Stderr       io.Writer
}

// RunStdioBridge 将 stdin 按行读取的 JSON-RPC 2.0 消息转发至 RockPan Streamable HTTP MCP 端点，
// 并将响应逐行写回 stdout；在 EOF 或 ctx 取消时优雅发送 DELETE 关闭会话。
func RunStdioBridge(ctx context.Context, cfg StdioBridgeConfig) error {
	endpoint := strings.TrimSpace(cfg.EndpointURL)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8732/mcp"
	}
	authKey := strings.TrimSpace(cfg.AuthKey)
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	maxLine := cfg.MaxLineBytes
	if maxLine <= 0 {
		maxLine = defaultStdioMaxLineBytes
	}
	in := cfg.Stdin
	if in == nil {
		in = os.Stdin
	}
	out := cfg.Stdout
	if out == nil {
		out = os.Stdout
	}
	errOut := cfg.Stderr
	if errOut == nil {
		errOut = os.Stderr
	}

	var sessionID string
	defer func() {
		if sessionID == "" {
			return
		}
		delCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		delReq, err := http.NewRequestWithContext(delCtx, http.MethodDelete, endpoint, nil)
		if err != nil {
			return
		}
		if authKey != "" {
			delReq.Header.Set("Authorization", "Bearer "+authKey)
		}
		delReq.Header.Set(sessionHeaderName, sessionID)
		resp, err := client.Do(delReq)
		if err == nil && resp != nil && resp.Body != nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}()

	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), maxLine)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}

		reqID, isNotify := extractSingleRPCID(line)

		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(line))
		if err != nil {
			if !isNotify {
				writeBridgeErrorLine(out, reqID, CodeInternalError, "构造 MCP 请求失败: "+err.Error())
			}
			continue
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "application/json, text/event-stream")
		if authKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+authKey)
		}
		if sessionID != "" {
			httpReq.Header.Set(sessionHeaderName, sessionID)
		}

		resp, err := client.Do(httpReq)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			msg := fmt.Sprintf("无法连接 RockPan MCP 服务 (%s): %v；请确认客户端或无头核心已启动并开启 AI/MCP 服务", endpoint, err)
			if !isNotify {
				writeBridgeErrorLine(out, reqID, CodeInternalError, msg)
			} else {
				_, _ = fmt.Fprintln(errOut, msg)
			}
			continue
		}

		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, int64(maxLine)))
		_ = resp.Body.Close()
		if sid := strings.TrimSpace(resp.Header.Get(sessionHeaderName)); sid != "" {
			sessionID = sid
		}
		if readErr != nil {
			if !isNotify {
				writeBridgeErrorLine(out, reqID, CodeInternalError, "读取 MCP 响应失败: "+readErr.Error())
			}
			continue
		}

		if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			if !isNotify {
				if trimmed := bytes.TrimSpace(respBody); len(trimmed) > 0 {
					var rpcResp RPCResponse
					if json.Unmarshal(trimmed, &rpcResp) == nil && rpcResp.Error != nil {
						if len(rpcResp.ID) == 0 && len(reqID) > 0 {
							rpcResp.ID = reqID
						}
						if rpcResp.JSONRPC == "" {
							rpcResp.JSONRPC = "2.0"
						}
						writeCompactLine(out, rpcResp)
						continue
					}
				}
				writeBridgeErrorLine(out, reqID, mapHTTPStatusToRPCCode(resp.StatusCode), bridgeStatusMessage(resp.StatusCode))
			}
			continue
		}

		trimmed := bytes.TrimSpace(respBody)
		if len(trimmed) == 0 {
			continue
		}
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/event-stream") {
			for _, payload := range extractSSEDataLines(trimmed) {
				writeCompactJSONRaw(out, payload)
			}
			continue
		}
		writeCompactJSONRaw(out, trimmed)
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("mcp stdio 读取失败: %w", err)
	}
	return nil
}

func extractSingleRPCID(line []byte) (json.RawMessage, bool) {
	if len(line) == 0 || line[0] != '{' {
		return nil, false
	}
	var peek struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(line, &peek) != nil {
		return nil, false
	}
	if len(peek.ID) == 0 || string(bytes.TrimSpace(peek.ID)) == "null" {
		return nil, true
	}
	return peek.ID, false
}

func mapHTTPStatusToRPCCode(status int) int {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return CodePermissionDenied
	case http.StatusTooManyRequests:
		return CodeRateLimited
	default:
		return CodeInternalError
	}
}

func bridgeStatusMessage(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "MCP 鉴权失败（401）：请检查 ROCKPAN_MCP_TOKEN 或配置中的 Bearer 密钥"
	case http.StatusForbidden:
		return "MCP 访问被拒绝（403）：请求 Host 或 Origin 不在允许范围"
	case http.StatusNotFound:
		return "MCP 会话已过期或端点不存在（404）"
	case http.StatusTooManyRequests:
		return "MCP 鉴权失败过于频繁（429），请稍后重试"
	default:
		return fmt.Sprintf("RockPan MCP 服务返回 HTTP %d", status)
	}
}

func writeBridgeErrorLine(w io.Writer, id json.RawMessage, code int, msg string) {
	writeCompactLine(w, RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   NewRPCError(code, msg, nil),
	})
}

func writeCompactLine(w io.Writer, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = w.Write(append(b, '\n'))
}

func writeCompactJSONRaw(w io.Writer, raw []byte) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		_, _ = w.Write(append(bytes.TrimSpace(raw), '\n'))
		return
	}
	buf.WriteByte('\n')
	_, _ = w.Write(buf.Bytes())
}

func extractSSEDataLines(raw []byte) [][]byte {
	var out [][]byte
	for _, line := range bytes.Split(raw, []byte("\n")) {
		trimmed := bytes.TrimSpace(line)
		if bytes.HasPrefix(trimmed, []byte("data:")) {
			payload := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
			if len(payload) > 0 {
				out = append(out, payload)
			}
		}
	}
	return out
}
