package local

import (
	"context"
	"io/fs"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/skill"
)

// Skills reads the same local source root used by the MCP supervisor.
func (h *Host) Skills(ctx context.Context) ([]skill.Record, []contracts.RepositoryScanIssue, error) {
	return skill.Scan(ctx, h.directory, "local", "")
}

func (h *Host) ReadSkillFile(ctx context.Context, id, revision, name string) ([]byte, error) {
	records, _, err := h.Skills(ctx)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if record.Skill.ID == id {
			return skill.ReadLocalFile(ctx, h.directory, record, revision, name)
		}
	}
	return nil, fs.ErrNotExist
}
