package enum

// HierarchySource is the kind of structure from which a schema rule derives
// its hierarchy. The rule name itself is chosen by the vault.
type HierarchySource string

const (
	FilesystemPath HierarchySource = "filesystem_path"
	IndentedList   HierarchySource = "indented_list"
)

type ScopeDirection string

const (
	ScopeSelf        ScopeDirection = "self"
	ScopeAncestors   ScopeDirection = "ancestors"
	ScopeDescendants ScopeDirection = "descendants"
	ScopeSiblings    ScopeDirection = "siblings"
	ScopeNeighbors   ScopeDirection = "neighbors"
	ScopeOutgoing    ScopeDirection = "outgoing"
	ScopeIncoming    ScopeDirection = "incoming"
)

type ScopeCombination string

const (
	ScopeUnion     ScopeCombination = "union"
	ScopeIntersect ScopeCombination = "intersect"
)

type EdgeDirection string

const (
	EdgeIn   EdgeDirection = "in"
	EdgeOut  EdgeDirection = "out"
	EdgeBoth EdgeDirection = "both"
)
