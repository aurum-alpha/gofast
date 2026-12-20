package problem

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// declarationPath is the service's declaration at the repository root.
var declarationPath = filepath.Join("..", "..", "problem-type-declaration.json")

type declaredType struct {
	Status  int      `json:"status"`
	Title   string   `json:"title"`
	Carries []string `json:"carries"`
	Retired bool     `json:"retired"`
}

type declaration struct {
	SchemaVersion int                     `json:"schema_version"`
	Service       string                  `json:"service"`
	Types         map[string]declaredType `json:"types"`
}

func readDeclaration(t *testing.T) declaration {
	t.Helper()
	data, err := os.ReadFile(declarationPath)
	if err != nil {
		t.Fatalf("reading the declaration: %v", err)
	}
	var d declaration
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		t.Fatalf("the declaration is not the shape this test reads: %v", err)
	}
	return d
}

// The types pinned for every product, as the fleet's register states them.
// They are written out here, apart from slug.go, so a change to either is a
// failure rather than a quiet agreement.
var pinned = map[Slug]struct {
	status int
	title  string
}{
	InternalError:  {500, "Internal error"},
	InvalidRequest: {422, "Invalid request"},
	MalformedBody:  {400, "Malformed body"},
}

var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// Every type the code can answer is pinned or declared, with the status and
// title declared for it; and the declaration lists nothing the code has
// dropped without marking it retired.
func TestEveryTypeIsPinnedOrDeclared(t *testing.T) {
	d := readDeclaration(t)
	if d.SchemaVersion != 1 {
		t.Fatalf("schema_version = %d", d.SchemaVersion)
	}
	if d.Service != "fastgen" {
		t.Errorf("service = %q; the declaration is fastgen's", d.Service)
	}

	for _, slug := range Slugs() {
		if !slugPattern.MatchString(slug.String()) {
			t.Errorf("%q is not a lower-case hyphenated slug", slug)
		}
		if want, isPinned := pinned[slug]; isPinned {
			if !slug.Pinned() {
				t.Errorf("%s is pinned by the register and slug.go does not say so", slug)
			}
			if slug.Status() != want.status || slug.Title() != want.title {
				t.Errorf("%s: code answers %d %q, the register pins %d %q", slug, slug.Status(), slug.Title(), want.status, want.title)
			}
			if _, repeated := d.Types[slug.String()]; repeated {
				t.Errorf("%s is pinned, so the declaration does not repeat it", slug)
			}
			continue
		}
		if slug.Pinned() {
			t.Errorf("slug.go marks %s pinned and the register does not pin it", slug)
		}
		declared, ok := d.Types[slug.String()]
		if !ok {
			t.Errorf("%s is answered and not declared in problem-type-declaration.json", slug)
			continue
		}
		if declared.Retired {
			t.Errorf("%s is declared retired and the code still answers it", slug)
		}
		if declared.Status != slug.Status() {
			t.Errorf("%s: code answers %d, declared %d", slug, slug.Status(), declared.Status)
		}
		if declared.Title != slug.Title() {
			t.Errorf("%s: code titles it %q, declared %q", slug, slug.Title(), declared.Title)
		}
		if len(declared.Carries) != 0 {
			t.Errorf("%s declares members %v and the document has none of them", slug, declared.Carries)
		}
	}

	for name, declared := range d.Types {
		if Slug(name).Known() || declared.Retired {
			continue
		}
		t.Errorf("%s is declared, not retired, and the code no longer answers it", name)
	}
}

func TestAnUnknownSlugHasNoStatusOrTitle(t *testing.T) {
	s := Slug("made-up")
	if s.Known() || s.Pinned() || s.Status() != 0 || s.Title() != "" {
		t.Fatalf("%q: known=%v pinned=%v status=%d title=%q", s, s.Known(), s.Pinned(), s.Status(), s.Title())
	}
}

func TestEachTypeHasOneStatusInTheErrorRange(t *testing.T) {
	for _, slug := range Slugs() {
		if slug.Status() < 400 || slug.Status() > 599 {
			t.Errorf("%s answers %d", slug, slug.Status())
		}
		if slug.Title() == "" {
			t.Errorf("%s has no title", slug)
		}
	}
}
