package purchases

type FamilyMember struct {
	ID       int64  `json:"id"`
	SourceID int64  `json:"source_id"`
	Name     string `json:"name"`
	Deleted  bool   `json:"is_deleted"`
	Resolved bool   `json:"resolved"`
}
type FamilyGroup struct {
	ID       int64          `json:"id"`
	Name     string         `json:"name"`
	Members  []FamilyMember `json:"members"`
	Warnings []string       `json:"warnings"`
	Blocked  bool           `json:"blocked"`
}
type FamilyParty struct {
	ID          int64         `json:"id"`
	Selected    int64         `json:"selected"`
	Groups      []FamilyGroup `json:"groups"`
	IDs         []int64       `json:"ids"`
	NeedsChoice bool          `json:"needs_choice"`
}
type Family struct {
	SnapshotID int64       `json:"snapshot_id"`
	Agency     FamilyParty `json:"agency"`
	Client     FamilyParty `json:"client"`
	Warnings   []string    `json:"warnings"`
}
