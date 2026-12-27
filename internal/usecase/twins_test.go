package usecase

import (
	"testing"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/stretchr/testify/assert"
)

// TwinPairsForTest shows the list to the tests outside this package.
func TwinPairsForTest(locale string) []domain.TwinPair {
	var out []domain.TwinPair
	for _, e := range twinEntries {
		out = append(out, e.in(locale))
	}
	return out
}

func TestTwinListIsComplete(t *testing.T) {
	seen := map[string]bool{}
	for _, locale := range []string{domain.LocaleUzLatn, domain.LocaleUzCyrl, domain.LocaleRu} {
		clear(seen)
		for _, p := range TwinPairsForTest(locale) {
			for _, id := range p.Questions {
				assert.False(t, seen[id], "%s is in two pairs", id)
				seen[id] = true
			}
			assert.NotEmpty(t, p.Note, "%v %s", p.Questions, locale)
			assert.Equal(t, p.Marks[0] == "", p.Marks[1] == "", "%v %s", p.Questions, locale)
		}
	}
}
