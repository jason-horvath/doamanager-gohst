package grid

import (
	"embed"
	"encoding/json"
	"strings"
)

// Source projections belong to the DOA application, not to the framework.
//
//go:embed sql/*.sql
var sourceQueries embed.FS

func SourceSQL(kind string) string {
	b, _ := sourceQueries.ReadFile("sql/" + kind + ".sql")
	return string(b)
}

func Validate(source, destination Book, settings Settings) error {
	if settings.SourceSheet < 0 || settings.SourceSheet >= len(source.Sheets) || settings.DestinationSheet < 0 || settings.DestinationSheet >= len(destination.Sheets) {
		return problem("Select an available source and destination worksheet.")
	}
	if settings.Format != "xlsx" && settings.Format != "csv" && settings.Format != "tsv" {
		return problem("Choose XLSX, CSV or TSV output.")
	}
	if len(settings.Mappings) > 180 || len(settings.Aliases) > 1000 {
		return problem("Too many mapping or alias decisions.")
	}
	seen := map[string]bool{}
	for _, a := range settings.Aliases {
		k := a.Field + "\x00" + strings.ToLower(strings.TrimSpace(a.Raw))
		if seen[k] {
			return problem("Use only one alias for each field and source value.")
		}
		seen[k] = true
		if a.Field == "" || Canonical(a.Field) != a.Field {
			return problem("Select an available alias field meaning.")
		}
		if len(a.Raw) > 32767 || len(a.Value) > 32767 {
			return problem("An alias exceeds the cell text limit.")
		}
	}
	for _, m := range settings.Mappings {
		if m.Canonical != "" && Canonical(m.Canonical) != m.Canonical {
			return problem("Select an available field meaning.")
		}
	}
	dest, e := Destination(destination.Sheets[settings.DestinationSheet], settings)
	if e != nil {
		return e
	}
	review := settings
	review.Mappings = append([]Mapping{}, settings.Mappings...)
	for i := range review.Mappings {
		review.Mappings[i].Approved = true
	}
	_, _, e = Transform(source.Sheets[settings.SourceSheet], dest, review, 1)
	return e
}

type problem string

func (e problem) Error() string { return string(e) }

//go:embed layout_fields.json
var layoutJSON []byte
var LayoutFields = func() map[string]string {
	var out map[string]string
	if e := json.Unmarshal(layoutJSON, &out); e != nil {
		panic(e)
	}
	return out
}()

func Destination(base Sheet, settings Settings) (Sheet, error) {
	base.Headers = append([]string{}, base.Headers...)
	seen := map[string]bool{}
	for _, h := range base.Headers {
		seen[Header(h)] = true
	}
	for _, h := range settings.ExtraColumns {
		if len(base.Headers) >= 180 || len(h) > 255 || Header(h) == "" || seen[Header(h)] {
			return base, problem("Additional destination columns need unique names and must fit within the 180-column limit.")
		}
		seen[Header(h)] = true
		base.Headers = append(base.Headers, h)
	}
	return base, nil
}

type LayoutField struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Order float64 `json:"order"`
}

func Sample(source Sheet, limit int) Sheet {
	out := source
	out.Headers = append([]string{}, source.Headers...)
	out.Rows = [][]string{}
	for _, row := range source.Rows[:min(limit, len(source.Rows))] {
		out.Rows = append(out.Rows, append([]string{}, row...))
	}
	return out
}

func HasMapping(settings Settings) bool {
	for _, m := range settings.Mappings {
		if m.Source != "" && m.Approved {
			return true
		}
	}
	return false
}
