// Package analyzer provides token counting and analysis functionality for MCP
// server artifacts including tools, prompts, and resources. It uses tiktoken
// encoding to count tokens compatible with various LLM models.
package analyzer

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkoukk/tiktoken-go"
)

// defaultTokenEncoding is the default tiktoken encoding used when no model is specified.
const defaultTokenEncoding = "cl100k_base"

// ToolTokens holds token count information for an MCP tool definition.
type ToolTokens struct {
	Name               string
	NameTokens         int
	DescTokens         int
	SchemaTokens       int
	OutputSchemaTokens int
	AnnotationsTokens  int
	TotalTokens        int
}

// PromptTokens holds token count information for an MCP prompt definition.
type PromptTokens struct {
	Name        string
	NameTokens  int
	DescTokens  int
	ArgsTokens  int
	TotalTokens int
}

// ResourceTokens holds token count information for an MCP resource or resource template.
type ResourceTokens struct {
	Name        string
	NameTokens  int
	URITokens   int
	DescTokens  int
	TotalTokens int
}

// TokenCounter counts tokens for MCP artifacts. It is safe for concurrent use;
// tiktoken-go does not document its encoder as such, so a mutex guards it.
type TokenCounter struct {
	mu  sync.Mutex
	enc *tiktoken.Tiktoken
}

// NewTokenCounter creates a TokenCounter for a model name (e.g. gpt-4o) or an
// encoding name (e.g. o200k_base). If model is empty, it uses
// defaultTokenEncoding.
func NewTokenCounter(model string) (*TokenCounter, error) {
	var (
		encoder *tiktoken.Tiktoken
		err     error
	)

	switch model {
	case "":
		encoder, err = tiktoken.GetEncoding(defaultTokenEncoding)
	case tiktoken.MODEL_O200K_BASE, tiktoken.MODEL_CL100K_BASE, tiktoken.MODEL_P50K_BASE,
		tiktoken.MODEL_P50K_EDIT, tiktoken.MODEL_R50K_BASE:
		encoder, err = tiktoken.GetEncoding(model)
	default:
		encoder, err = tiktoken.EncodingForModel(model)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to get encoding: %w", err)
	}

	return &TokenCounter{enc: encoder}, nil
}

// CountTokens returns the number of tokens in the given text.
func (c *TokenCounter) CountTokens(text string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.enc.Encode(text, nil, nil))
}

// countJSON returns the number of tokens in v's JSON encoding.
func (c *TokenCounter) countJSON(v any) (int, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	return c.CountTokens(string(b)), nil
}

// AnalyzeTool counts tokens in a tool's name, description, input schema,
// output schema, and annotations.
func (c *TokenCounter) AnalyzeTool(tool *mcp.Tool) (ToolTokens, error) {
	t := ToolTokens{
		Name:       tool.Name,
		NameTokens: c.CountTokens(tool.Name),
		DescTokens: c.CountTokens(tool.Description),
	}

	var err error
	if t.SchemaTokens, err = c.countJSON(tool.InputSchema); err != nil {
		return ToolTokens{}, fmt.Errorf("failed to marshal input schema: %w", err)
	}
	if tool.OutputSchema != nil {
		if t.OutputSchemaTokens, err = c.countJSON(tool.OutputSchema); err != nil {
			return ToolTokens{}, fmt.Errorf("failed to marshal output schema: %w", err)
		}
	}
	if tool.Annotations != nil {
		if t.AnnotationsTokens, err = c.countJSON(tool.Annotations); err != nil {
			return ToolTokens{}, fmt.Errorf("failed to marshal annotations: %w", err)
		}
	}

	t.TotalTokens = t.NameTokens + t.DescTokens + t.SchemaTokens + t.OutputSchemaTokens + t.AnnotationsTokens
	return t, nil
}

// AnalyzePrompt counts tokens in a prompt's name, description, and arguments.
func (c *TokenCounter) AnalyzePrompt(prompt *mcp.Prompt) (PromptTokens, error) {
	argsTokens, err := c.countJSON(prompt.Arguments)
	if err != nil {
		return PromptTokens{}, fmt.Errorf("failed to marshal prompt arguments: %w", err)
	}
	nameTokens := c.CountTokens(prompt.Name)
	descTokens := c.CountTokens(prompt.Description)

	return PromptTokens{
		Name:        prompt.Name,
		NameTokens:  nameTokens,
		DescTokens:  descTokens,
		ArgsTokens:  argsTokens,
		TotalTokens: nameTokens + descTokens + argsTokens,
	}, nil
}

// AnalyzeResource counts tokens in a resource's name, URI, and description.
func (c *TokenCounter) AnalyzeResource(r *mcp.Resource) ResourceTokens {
	return c.resourceTokens(r.Name, r.URI, r.Description)
}

// AnalyzeResourceTemplate counts tokens in a resource template's name, URI template, and description.
func (c *TokenCounter) AnalyzeResourceTemplate(t *mcp.ResourceTemplate) ResourceTokens {
	return c.resourceTokens(t.Name, t.URITemplate, t.Description)
}

func (c *TokenCounter) resourceTokens(name, uri, desc string) ResourceTokens {
	nameTokens := c.CountTokens(name)
	uriTokens := c.CountTokens(uri)
	descTokens := c.CountTokens(desc)

	return ResourceTokens{
		Name:        name,
		NameTokens:  nameTokens,
		URITokens:   uriTokens,
		DescTokens:  descTokens,
		TotalTokens: nameTokens + uriTokens + descTokens,
	}
}
