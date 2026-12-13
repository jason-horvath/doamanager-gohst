package render

import (
	"context"
	"fmt"
	"gohst/internal/config"
	"gohst/internal/utils"
	"html"
	"html/template"
	"log/slog"
	"path"
	"strings"
)

const stylesheetEntry = "assets/css/entry.css"

type assetContextKey struct{}

func withPageAssets(ctx context.Context, entries []string) context.Context {
	return context.WithValue(ctx, assetContextKey{}, append([]string(nil), entries...))
}

// AssetsHead stays layout-owned. The selected Page supplies optional JS entries;
// a normal server-rendered page includes only the shared stylesheet.
func AssetsHead(contexts ...context.Context) template.HTML {
	entries := []string{stylesheetEntry}
	if len(contexts) > 0 {
		if page, ok := contexts[0].Value(assetContextKey{}).([]string); ok {
			entries = append(entries, page...)
		}
	}
	if !config.GetAppConfig().IsProduction() {
		origin := config.GetEnv("VITE_ORIGIN", fmt.Sprintf("http://localhost:%d", config.Vite.Port)).(string)
		tags := `<script type="module" src="` + origin + `/@vite/client"></script>`
		seen := map[string]bool{}
		for _, entry := range entries {
			if seen[entry] || !validAssetPath(entry) {
				continue
			}
			seen[entry] = true
			if strings.HasSuffix(entry, ".css") {
				tags += `<link rel="stylesheet" href="` + origin + `/` + html.EscapeString(entry) + `">`
			} else {
				tags += `<script type="module" src="` + origin + `/` + html.EscapeString(entry) + `"></script>`
			}
		}
		return template.HTML(tags)
	}
	tags, err := manifestHead(config.Vite.Manifest, entries, utils.BuildDistURL)
	if err != nil {
		slog.Error("page assets unavailable", "error", err)
		return ""
	}
	return template.HTML(tags)
}
func validAssetPath(file string) bool {
	return file != "" && !strings.HasPrefix(file, "/") && path.Clean(file) == file && file != ".." && !strings.HasPrefix(file, "../") && !strings.ContainsAny(file, `\:?#`)
}
func manifestHead(manifest config.Manifest, entries []string, url func(string) string) (string, error) {
	var tags strings.Builder
	emitted := map[string]bool{}
	visited := map[string]bool{}
	emit := func(file, kind string) error {
		if !validAssetPath(file) {
			return fmt.Errorf("invalid built asset path")
		}
		if emitted[file] {
			return nil
		}
		emitted[file] = true
		if kind == "css" {
			fmt.Fprintf(&tags, `<link rel="stylesheet" href="%s">`, html.EscapeString(url(file)))
		} else {
			fmt.Fprintf(&tags, `<script type="module" src="%s"></script>`, html.EscapeString(url(file)))
		}
		return nil
	}
	var styles func(string) error
	styles = func(key string) error {
		if visited[key] {
			return nil
		}
		visited[key] = true
		entry, ok := manifest[key]
		if !ok {
			return fmt.Errorf("manifest entry %q missing", key)
		}
		for _, dependency := range entry.Imports {
			if err := styles(dependency); err != nil {
				return err
			}
		}
		for _, css := range entry.CSS {
			if err := emit(css, "css"); err != nil {
				return err
			}
		}
		if strings.HasSuffix(entry.File, ".css") {
			return emit(entry.File, "css")
		}
		return nil
	}
	for _, key := range entries {
		if err := styles(key); err != nil {
			return "", err
		}
		entry := manifest[key]
		if strings.HasSuffix(entry.File, ".js") {
			if err := emit(entry.File, "js"); err != nil {
				return "", err
			}
		}
	}
	return tags.String(), nil
}
func StaticAssetURL(file string) string { return utils.BuildDistURL(file) }
