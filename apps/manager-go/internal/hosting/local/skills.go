package local

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/skill"
	"golang.org/x/sync/singleflight"
)

const skillCacheLifetime = 30 * time.Second

type skillSnapshot struct {
	records []skill.Record
	issues  []contracts.RepositoryScanIssue
}

type skillCache struct {
	mu         sync.Mutex
	group      singleflight.Group
	value      skillSnapshot
	expires    time.Time
	generation uint64
}

func (c *skillCache) invalidate() {
	c.mu.Lock()
	c.expires = time.Time{}
	c.generation++
	c.mu.Unlock()
}

func (c *skillCache) read() (skillSnapshot, bool, uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.value, time.Now().Before(c.expires), c.generation
}

// Skills shares a short-lived content-pinned snapshot across directory, detail
// and attachment requests. A selected attachment is still hashed on every read.
func (h *Host) Skills(ctx context.Context) ([]skill.Record, []contracts.RepositoryScanIssue, error) {
	return h.skills.load(ctx, h.lifetime, func(ctx context.Context) (skillSnapshot, error) {
		records, issues, err := skill.Scan(ctx, h.directory, "local", "")
		return skillSnapshot{records, issues}, err
	})
}

func (h *Host) RefreshSkills(ctx context.Context) ([]skill.Record, []contracts.RepositoryScanIssue, error) {
	h.skills.invalidate()
	return h.Skills(ctx)
}

func (c *skillCache) load(ctx, lifetime context.Context, scan func(context.Context) (skillSnapshot, error)) ([]skill.Record, []contracts.RepositoryScanIssue, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	value, fresh, generation := c.read()
	if !fresh {
		result := c.group.DoChan(strconv.FormatUint(generation, 10), func() (any, error) {
			if value, fresh, _ := c.read(); fresh {
				return value, nil
			}
			if lifetime == nil {
				lifetime = context.Background()
			}
			scanCtx, cancel := context.WithTimeout(lifetime, time.Minute)
			defer cancel()
			value, err := scan(scanCtx)
			if err == nil {
				c.mu.Lock()
				if c.generation == generation {
					c.value, c.expires = value, time.Now().Add(skillCacheLifetime)
				}
				c.mu.Unlock()
			}
			return value, err
		})
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case result := <-result:
			if result.Err != nil {
				return nil, nil, result.Err
			}
			value = result.Val.(skillSnapshot)
		}
	}
	return skill.CloneRecords(value.records), slices.Clone(value.issues), nil
}

func (h *Host) ReadSkillFile(ctx context.Context, id, revision, name string) ([]byte, error) {
	records, _, err := h.Skills(ctx)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if record.Skill.ID == id {
			data, err := skill.ReadLocalFile(ctx, h.directory, record, revision, name)
			if errors.Is(err, skill.ErrChanged) || errors.Is(err, fs.ErrNotExist) {
				h.skills.invalidate()
			}
			return data, err
		}
	}
	return nil, fs.ErrNotExist
}
