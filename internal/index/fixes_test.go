package index

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestGoal3BackendFixes(t *testing.T) {
	ctx := t.Context()

	// 1. Formatted wikilink alias rewrite [[Old|**bold**]] without type-assertion panic.
	t.Run("FormattedWikilinkAliasMove", func(t *testing.T) {
		s, root := fixture(t)
		write(t, root, "Old.md", "# Old\n")
		write(t, root, "Ref.md", "# Ref\nSee [[Old|**bold** alias]] and [[Old|`code`]].\n")
		syncNow(t, s, root)
		oldNote, err := s.Note(ctx, "Old.md")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.MoveNote(ctx, root, ArchiveRequest{Path: "Old.md", Destination: "sub/Renamed.md", ExpectedHash: oldNote.ContentHash}); err != nil {
			t.Fatalf("MoveNote with formatted wikilink alias failed: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(root, "Ref.md"))
		if err != nil {
			t.Fatal(err)
		}
		got := string(raw)
		if !strings.Contains(got, "[[Renamed|**bold** alias]]") || !strings.Contains(got, "[[Renamed|`code`]]") {
			t.Fatalf("unexpected rewritten aliases:\n%s", got)
		}
	})

	// 2. Quoted YAML frontmatter keys & empty frontmatter, while thematic breaks remain Markdown.
	t.Run("QuotedKeysAndEmptyFrontmatter", func(t *testing.T) {
		fm, off := frontmatter("---\n\"foo/bar\": 1\n'foo:bar': two\n---\n# Title\n")
		if off == 0 || !strings.Contains(fm, `"foo/bar"`) {
			t.Fatalf("quoted YAML keys rejected: fm=%q off=%d", fm, off)
		}
		fmEmpty, offEmpty := frontmatter("---\n---\n# Empty FM\n")
		if offEmpty == 0 || fmEmpty != "" {
			t.Fatalf("empty frontmatter rejected: fm=%q off=%d", fmEmpty, offEmpty)
		}
		if fmBreak, offBreak := frontmatter("---\n# Heading\n[link](child.md)\n---\n"); offBreak != 0 || fmBreak != "" {
			t.Fatalf("thematic break misparsed as frontmatter: fm=%q off=%d", fmBreak, offBreak)
		}
	})

	// 3. Scoped propertyRule does not drop wikilinks in other folders; inline key:: scoped to value span.
	t.Run("ScopedPropertyRuleAndInlineSpan", func(t *testing.T) {
		s, root := fixture(t)
		write(t, root, schemaFilename, "relations:\n  - name: depends_on\n")
		write(t, root, "scoped/"+schemaFilename, "properties:\n  custom_ref: {type: string}\n")
		write(t, root, "Target.md", "# Target\n")
		write(t, root, "Cache.md", "# Cache\n")
		write(t, root, "Other.md", "# Other\n")
		write(t, root, "Peer.md", "# Peer\n")
		write(t, root, "Extra.md", "# Extra\n")
		write(t, root, "outside/Note.md", "---\ncustom_ref: \"[[/Target.md]]\"\n---\n# Outside\nCheck [depends_on:: [[Cache]]] and [[Other]] later.\ndepends_on:: [[Peer]] but not [[Extra]]\n")
		syncNow(t, s, root)
		n, err := s.Note(ctx, "outside/Note.md")
		if err != nil {
			t.Fatal(err)
		}
		rels := map[string]string{}
		for _, l := range n.Links {
			rels[l.Target] = l.Relation
		}
		if rels["Target.md"] != "custom_ref" || rels["Cache.md"] != "depends_on" || rels["Other.md"] != "links_to" || rels["Peer.md"] != "depends_on" || rels["Extra.md"] != "links_to" {
			t.Fatalf("unexpected link relations: %+v (links=%+v)", rels, n.Links)
		}
	})

	// 4. ParentCycle with scope == "" checks named hierarchy scopes for a given path.
	t.Run("ParentCycleNamedScopeFallback", func(t *testing.T) {
		s, root := fixture(t)
		write(t, root, schemaFilename, "relations:\n  - name: part_of\n    is_hierarchy: true\n    tree_scope: projects\n")
		write(t, root, "A.md", "---\npart_of: \"[[B]]\"\n---\n# A\n")
		write(t, root, "B.md", "---\npart_of: \"[[A]]\"\n---\n# B\n")
		syncNow(t, s, root)
		cycle, err := s.ParentCycle(ctx, "A.md", "", EdgeFilter{})
		if err != nil || len(cycle) != 3 {
			t.Fatalf("expected 3-node cycle for A.md with empty scope, got %v (err=%v)", cycle, err)
		}
	})

	// 5. Shared :memory: DSN supports concurrent readDB + db transactions without deadlock.
	t.Run("MemorySharedPoolNoDeadlock", func(t *testing.T) {
		s, err := Open(":memory:")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		readDB, writeDB := s.Databases()
		rtx, err := readDB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer rtx.Rollback()
		var count int64
		if err := rtx.QueryRowContext(ctx, "SELECT COUNT(*) FROM notes").Scan(&count); err != nil {
			t.Fatal(err)
		}
		wtx, err := writeDB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = wtx.Rollback()
	})

	// 6. EPERM / EXDEV hardlink fallback.
	t.Run("HardlinkFallbackEPERMAndEXDEV", func(t *testing.T) {
		s, root := fixture(t)
		dir, err := os.OpenRoot(root)
		if err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
		if err := os.MkdirAll(filepath.Join(root, "nested"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := s.createOnLinkError(ctx, dir, filepath.FromSlash("nested/a.md"), "# A\n", syscall.EPERM, false); err != nil {
			t.Fatalf("EPERM fallback failed: %v", err)
		}
		if err := s.createOnLinkError(ctx, dir, filepath.FromSlash("nested/b.md"), "# B\n", syscall.EXDEV, false); err != nil {
			t.Fatalf("EXDEV fallback failed: %v", err)
		}
	})
}
