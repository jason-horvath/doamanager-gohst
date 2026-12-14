package planner

import (
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"testing"
)

func TestOriginalReferencePolicy(t *testing.T) {
	if os.Getenv("DOA_PHP_FEATURE_ORACLE") != "1" {
		t.Skip("explicit original reference policy check")
	}
	out, e := exec.Command("php", "-d", "zend.exception_ignore_args=1", "../../scripts/characterize_planner_reference.php", "../../../doamanager").CombinedOutput()
	if e != nil {
		t.Fatal(e, string(out))
	}
	var original struct {
		IDs      []int64  `json:"ids"`
		Prefixes []string `json:"prefixes"`
	}
	if e = json.Unmarshal(out, &original); e != nil {
		t.Fatal(e)
	}
	ids := ReferenceIDs()
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if !reflect.DeepEqual(ids, original.IDs) {
		t.Fatal(ids, original.IDs)
	}
	for _, prefix := range original.Prefixes {
		if ReferenceBrand(99999, prefix+" Regional") == "" {
			t.Fatal("Missing source prefix", prefix)
		}
	}
	t.Log("Native reference inventory policy preserves all 14 original core IDs/aliases and all three UI regional-name prefixes")
}
