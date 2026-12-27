package usecase

import (
	"testing"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/stretchr/testify/assert"
)

// NumberQuestionsForTest shows a group's questions to the tests outside this
// package.
func NumberQuestionsForTest(group string) []string {
	for _, g := range numberGroups {
		if g.ID == group {
			return g.questions()
		}
	}
	return nil
}

func TestNumberListIsComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, g := range numberGroups {
		assert.NotEmpty(t, g.questions(), g.ID)
		for _, id := range g.questions() {
			assert.False(t, seen[id], "%s is there twice", id)
			seen[id] = true
		}
		for _, locale := range []string{domain.LocaleUzLatn, domain.LocaleUzCyrl, domain.LocaleRu} {
			group := g.in(locale)
			assert.NotEmpty(t, group.Title)
			for _, s := range group.Sections {
				assert.NotEmpty(t, s.Title, "%s %s", g.ID, locale)
				for _, n := range s.Numbers {
					assert.NotEmpty(t, n.Value)
					assert.NotEmpty(t, n.Unit, "%s %s %s", g.ID, n.Value, locale)
					assert.NotEmpty(t, n.Facts)
					assert.NotContains(t, n.Facts, "", "%s %s %s", g.ID, n.Value, locale)
				}
			}
		}
		for _, s := range g.Sections {
			for _, n := range s.Numbers {
				for _, f := range n.Facts {
					assert.NotEmpty(t, f.Questions, "%s: no question behind it", f.Uz)
				}
			}
		}
	}
}
