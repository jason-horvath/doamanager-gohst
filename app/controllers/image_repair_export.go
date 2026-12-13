package controllers

import (
	"encoding/csv"
	"fmt"
	"gohst/app/imagerepair"
	"net/http"
	"strconv"
	"strings"
)

func (c *ImageRepairController) Export(w http.ResponseWriter, r *http.Request) {
	a, ok := c.staff(w, r, c.accounts, isAPI(r))
	if !ok {
		return
	}
	all, e := c.images.Report(r.Context(), a, pathID(r))
	if e != nil {
		c.failure(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=campaign-%d-inventory-issues.csv", pathID(r)))
	writer := csv.NewWriter(w)
	defer writer.Flush()
	fields := []string{"unitNumber", "marketId", "description", "imageId", "poorImage", "locationName", "city", "state", "zip", "tab18plus", "dailyEffectiveCirculation", "latitude", "longitude", "width", "height", "bbRead", "direction", "adLength", "loopLength", "isIlluminated", "typeId", "adWidth", "adHeight"}
	writer.Write(append([]string{"ID", "Issues"}, fields...))
	for _, i := range all {
		record := []string{strconv.FormatInt(i.ID, 10), strings.Join(imagerepair.Issues(i), "; ")}
		for _, k := range fields {
			v := i.Value(k)
			if strings.HasPrefix(v, "=") || strings.HasPrefix(v, "+") || strings.HasPrefix(v, "-") || strings.HasPrefix(v, "@") || strings.HasPrefix(v, "\t") || strings.HasPrefix(v, "\r") {
				v = "'" + v
			}
			record = append(record, v)
		}
		writer.Write(record)
	}
}
