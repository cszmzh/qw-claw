package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cszmzh/qw-claw/internal/schema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultMCPToolTimeout = 60 * time.Second

// MCPServerConfig 单个 MCP Server 配置，字段与 Cursor / CodeBuddy 的 mcp.json 保持一致
type MCPServerConfig struct {
	URL      string            `json:"url"`
	Headers  map[string]string `json:"headers"`
	Timeout  int               `json:"timeout"` // 单次工具调用超时（毫秒）
	Disabled bool              `json:"disabled"`
}

type mcpConfigFile struct {
	MCPServers map[string]MCPServerConfig `json:"mcpServers"`
}

// LoadMCPConfig 读取 mcp.json，文件不存在时返回空配置
func LoadMCPConfig(path string) (map[string]MCPServerConfig, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var file mcpConfigFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	return file.MCPServers, nil
}

// MCPTool 将远端 MCP Server 的单个工具适配为 BaseTool
type MCPTool struct {
	session *mcp.ClientSession
	tool    *mcp.Tool
	timeout time.Duration
}

func (t *MCPTool) Name() string {
	return t.tool.Name
}

// Definition 直接透传 MCP Server 声明的工具描述和参数 JSON schema
func (t *MCPTool) Definition() schema.ToolDefinition {
	return schema.ToolDefinition{
		Name:        t.tool.Name,
		Description: t.tool.Description,
		InputSchema: t.tool.InputSchema,
	}
}

func (t *MCPTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	// 1. 参数原样透传给 MCP Server，由其自行校验
	params := &mcp.CallToolParams{Name: t.tool.Name}
	if len(args) > 0 {
		params.Arguments = args
	}

	// 2. 超时限制，防止远端卡住拖垮整个 Agent 循环
	timeoutCtx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()

	res, err := t.session.CallTool(timeoutCtx, params)
	if err != nil {
		return "", newToolError(schema.ErrMCPCallFailed, "调用 MCP 工具失败", err)
	}

	// 3. 业务错误交给 Registry 标记 IsError，利用模型的自纠错能力
	output := mcpResultToText(res)
	if res.IsError {
		return "", newToolError(schema.ErrMCPCallFailed, output, nil)
	}
	if output == "" {
		return "工具执行成功，无输出。", nil
	}

	// 4. 长度截断保护
	const maxLen = 8000
	if len(output) > maxLen {
		return fmt.Sprintf("%s\n\n...[工具输出过长，已截断至前 %d 字节]...", output[:maxLen], maxLen), nil
	}
	return output, nil
}

// mcpResultToText 拼接文本内容，非文本内容（图片、资源等）以 JSON 形式兜底
func mcpResultToText(res *mcp.CallToolResult) string {
	var parts []string
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
			continue
		}
		b, _ := json.Marshal(content)
		parts = append(parts, string(b))
	}
	if len(parts) == 0 && res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		parts = append(parts, string(b))
	}
	return strings.Join(parts, "\n")
}

// ConnectMCPServer 连接 MCP Server，拉取工具列表并转换为 BaseTool
// 调用方负责在退出时关闭返回的 session
func ConnectMCPServer(ctx context.Context, name string, cfg MCPServerConfig) ([]BaseTool, *mcp.ClientSession, error) {
	if cfg.URL == "" {
		return nil, nil, errors.New("缺少 url 字段（暂不支持 stdio 类型）")
	}

	transport := &mcp.StreamableClientTransport{Endpoint: cfg.URL}
	if len(cfg.Headers) > 0 {
		transport.HTTPClient = &http.Client{Transport: &headerTransport{headers: cfg.Headers}}
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "qw-claw", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("连接失败: %w", err)
	}

	timeout := defaultMCPToolTimeout
	if cfg.Timeout > 0 {
		timeout = time.Duration(cfg.Timeout) * time.Millisecond
	}

	// 封装 MCP Server 返回的工具
	var tools []BaseTool
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			_ = session.Close()
			return nil, nil, fmt.Errorf("拉取工具列表失败: %w", err)
		}
		tools = append(tools, &MCPTool{session: session, tool: tool, timeout: timeout})
	}

	log.Printf("[MCP] %s 连接成功，共 %d 个工具\n", name, len(tools))
	return tools, session, nil
}

// headerTransport 为每个请求附加 mcp.json 中配置的 headers
type headerTransport struct {
	headers map[string]string
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	return http.DefaultTransport.RoundTrip(req)
}
