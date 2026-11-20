package adminapi

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/skill"
	sourcecatalog "github.com/mcp-platform/manager/internal/source/catalog"
)

func (api *API) skillRecords(ctx context.Context, refresh bool) ([]skill.Record, []contracts.RepositoryScanIssue, error) {
	if host := api.plane.LocalSources(); host != nil {
		if refresh {
			return host.RefreshSkills(ctx)
		}
		return host.Skills(ctx)
	}
	if service := api.plane.Catalog(); service != nil {
		records, err := service.Skills(ctx)
		issues := []contracts.RepositoryScanIssue{}
		for _, record := range records {
			for _, issue := range skill.MetadataIssues(record.Skill) {
				if record.Skill.RepoID != "" {
					issue.Subdir = record.Skill.RepoID + "/" + issue.Subdir
				}
				issues = append(issues, issue)
			}
		}
		return records, issues, err
	}
	return []skill.Record{}, nil, nil
}

func skillRefresh(r *http.Request) (bool, bool) {
	values := r.URL.Query()["refresh"]
	if len(values) == 0 {
		return false, true
	}
	if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
		return false, false
	}
	return values[0] == "true", true
}

func (api *API) apiSkills(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) || !api.requireAdmin(w, r) {
		return
	}
	values := r.URL.Query()
	refresh, valid := skillRefresh(r)
	if !valid {
		apiError(w, http.StatusBadRequest, "invalid refresh")
		return
	}
	offset, limit := 0, 24
	for _, field := range []struct {
		name     string
		value    *int
		min, max int
	}{
		{"offset", &offset, 0, 100000}, {"limit", &limit, 1, 100},
	} {
		if values.Has(field.name) {
			v, err := strconv.Atoi(values.Get(field.name))
			if err != nil || len(values[field.name]) != 1 || v < field.min || v > field.max {
				apiError(w, http.StatusBadRequest, "invalid "+field.name)
				return
			}
			*field.value = v
		}
	}
	if len(values["q"]) > 1 || len(values["repoId"]) > 1 || utf8.RuneCountInString(values.Get("q")) > 200 {
		apiError(w, http.StatusBadRequest, "invalid skill filters")
		return
	}
	records, issues, err := api.skillRecords(r.Context(), refresh)
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, "Skill directory is temporarily unavailable")
		return
	}
	items := sourcecatalog.SkillSummaries(records)
	sources, matches := []string{}, []contracts.Skill{}
	terms := strings.Fields(strings.ToLower(values.Get("q")))
	for _, item := range items {
		if !slices.Contains(sources, item.RepoID) {
			sources = append(sources, item.RepoID)
		}
		if repo := values.Get("repoId"); repo != "" && repo != item.RepoID {
			continue
		}
		text := strings.ToLower(item.Name + " " + item.Description + " " + item.RepoID + " " + item.Path)
		if slices.ContainsFunc(terms, func(term string) bool { return !strings.Contains(text, term) }) {
			continue
		}
		matches = append(matches, item)
	}
	sort.Strings(sources)
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Name != matches[j].Name {
			return matches[i].Name < matches[j].Name
		}
		return matches[i].ID < matches[j].ID
	})
	result := contracts.SkillList{Items: []contracts.Skill{}, Total: len(matches), Offset: offset, Limit: limit, Sources: sources, Issues: issues}
	if offset < len(matches) {
		result.Items = matches[offset:min(offset+limit, len(matches))]
	}
	apiWriteJSON(w, http.StatusOK, result)
}

func (api *API) apiSkill(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) || !api.requireAdmin(w, r) {
		return
	}
	refresh, valid := skillRefresh(r)
	if !valid {
		apiError(w, http.StatusBadRequest, "invalid refresh")
		return
	}
	records, _, err := api.skillRecords(r.Context(), refresh)
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, "Skill directory is temporarily unavailable")
		return
	}
	for _, record := range records {
		if record.Skill.ID != r.PathValue("id") {
			continue
		}
		apiWriteJSON(w, http.StatusOK, contracts.SkillDetail{Skill: record.Skill, Body: record.Body, Files: record.Files})
		return
	}
	apiError(w, http.StatusNotFound, "Unknown skill")
}

func (api *API) apiSkillFile(w http.ResponseWriter, r *http.Request) {
	if !api.methods(w, r, http.MethodGet) || !api.requireAdmin(w, r) {
		return
	}
	values := r.URL.Query()
	if len(values["path"]) != 1 || len(values["commit"]) != 1 {
		apiError(w, http.StatusBadRequest, "path and commit are required")
		return
	}
	var data []byte
	var err error
	if host := api.plane.LocalSources(); host != nil {
		data, err = host.ReadSkillFile(r.Context(), r.PathValue("id"), values.Get("commit"), values.Get("path"))
	} else if service := api.plane.Catalog(); service != nil {
		data, err = service.ReadSkillFile(r.Context(), r.PathValue("id"), values.Get("commit"), values.Get("path"))
	} else {
		err = fs.ErrNotExist
	}
	if err != nil {
		switch {
		case errors.Is(err, sourcecatalog.ErrSkillChanged), errors.Is(err, skill.ErrChanged):
			apiError(w, http.StatusConflict, err.Error())
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrPermission):
			apiError(w, http.StatusNotFound, "Skill file is unavailable or exceeds 1 MiB")
		default:
			apiError(w, http.StatusServiceUnavailable, "Skill file is temporarily unavailable; sync the repository and refresh the directory")
		}
		return
	}
	result := contracts.SkillFileContent{Path: values.Get("path"), MediaType: http.DetectContentType(data), Encoding: "utf8", Content: string(data)}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) || strings.HasPrefix(result.MediaType, "image/") {
		result.Encoding, result.Content = "base64", base64.StdEncoding.EncodeToString(data)
	}
	w.Header().Set("Cache-Control", "no-store")
	apiWriteJSON(w, http.StatusOK, result)
}
