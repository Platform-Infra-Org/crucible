package learn

import (
	"encoding/json"
	"strings"
	"testing"

	"crucible/internal/config"
)

func TestCatalogListsEveryTrainingAndYourTeams(t *testing.T) {
	s, u, leader := fixture(t)
	s.State().Heads = map[string]string{"forge-101": "abc"}
	cat, err := s.Catalog(u)
	if err != nil || len(cat) == 0 {
		t.Fatalf("catalog %v %v", cat, err)
	}
	var f101 *CatalogEntry
	for i := range cat {
		if cat[i].ID == "forge-101" {
			f101 = &cat[i]
		}
	}
	if f101 == nil || !f101.Available || f101.Modules != 3 || len(f101.Enrolled) != 1 || f101.Enrolled[0].ID != "forge" {
		t.Fatalf("forge-101 entry %+v", f101)
	}
	if f101.Owner == "" || f101.Owner != f101.Enrolled[0].Name {
		t.Fatalf("forge-101 is owned by forge: %+v", f101.Owner)
	}
	cat, _ = s.Catalog(leader)
	for _, c := range cat {
		if len(c.Enrolled) != 0 {
			t.Fatalf("the leader is enrolled in nothing: %+v", c)
		}
	}
}

func TestCatalogUnownedTrainingHasNoOwner(t *testing.T) {
	s, u, _ := fixture(t)
	st := s.State()
	st.Platform.Trainings["orphan"] = config.TrainingRef{}
	cat, err := s.Catalog(u)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cat {
		if c.ID != "orphan" {
			continue
		}
		b, _ := json.Marshal(c)
		if c.Owner != "" || strings.Contains(string(b), `"owner"`) {
			t.Fatalf("an unowned training has no owner: %s", b)
		}
		return
	}
	t.Fatal("orphan missing from the catalog")
}
