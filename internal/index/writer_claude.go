package index

import (
	"fmt"

	"github.com/psacc/omnisess/internal/model"
)

// SessionFromModel converts a unified model.Session (as returned by the
// Claude source `Get`) into the index-shaped Session. The fields on
// model.ToolCall — populated by the Claude parser — carry all the
// data the index needs; index does not import any source package directly.
//
// `providerName` is the OTel gen_ai.provider.name value ('anthropic' for Claude).
func SessionFromModel(s *model.Session, providerName string) *Session {
	if s == nil {
		return nil
	}
	out := &Session{
		ConversationID: s.ID,
		ProviderName:   providerName,
		Tool:           string(s.Tool),
		Project:        s.Project,
		Branch:         s.Branch,
		Title:          s.Title,
		RequestModel:   s.Model,
		ResponseModel:  s.Model,
		StartedAt:      s.StartedAt,
		UpdatedAt:      s.UpdatedAt,
	}
	for i, m := range s.Messages {
		if m.Content != "" {
			out.Messages = append(out.Messages, MessageRow{
				Seq:       i,
				Role:      string(m.Role),
				Timestamp: m.Timestamp,
				Content:   m.Content,
			})
		}
		if m.Role == model.RoleAssistant {
			out.TotalInputTokens += m.UsageInputTokens
			out.TotalOutputTokens += m.UsageOutputTokens
			out.TotalCacheCreateTokens += m.UsageCacheCreationInputTokens
			out.TotalCacheReadTokens += m.UsageCacheReadInputTokens
		}
		for j, tc := range m.ToolCalls {
			id := tc.ID
			if id == "" {
				// Sources without call IDs would otherwise collide on the
				// (conversation_id, tool_call_id) primary key.
				id = fmt.Sprintf("seq-%d-%d", i, j)
			}
			out.ToolCalls = append(out.ToolCalls, ToolCallRow{
				ToolCallID:       id,
				ToolName:         tc.Name,
				ToolType:         ToolType(tc.Name),
				OperationName:    "execute_tool",
				IsError:          tc.IsError,
				Timestamp:        m.Timestamp,
				FilePath:         tc.FilePath,
				FileOp:           tc.FileOp,
				FileLinesAdded:   tc.FileLinesAdded,
				FileLinesRemoved: tc.FileLinesRemoved,
				FileContentSize:  tc.FileContentSize,
				ArgumentsJSON:    tc.Input,
				ResultJSON:       tc.Output,
			})
		}
	}
	return out
}
