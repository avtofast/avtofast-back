package files

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAudioCatalog(t *testing.T) {
	dir := t.TempDir()
	c := NewAudioCatalog(dir)
	assert.Empty(t, c.AudioURL("pd_1", domain.LocaleUzLatn), "nothing published yet")

	path := filepath.Join(dir, "explainers", "audio.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	write := func(s string, at time.Time) {
		require.NoError(t, os.WriteFile(path, []byte(s), 0o644))
		require.NoError(t, os.Chtimes(path, at, at))
		c.checked = time.Time{}
	}
	now := time.Now()

	write(`{"pd_1-uz":"aaaa1111"}`, now)
	assert.Equal(t, "/medias/explainers/pd_1-uz.aaaa1111.m4a", c.AudioURL("pd_1", domain.LocaleUzLatn))
	assert.Equal(t, "/medias/explainers/pd_1-uz.aaaa1111.m4a", c.AudioURL("pd_1", domain.LocaleUzCyrl), "Cyrillic readers hear the same Uzbek")
	assert.Empty(t, c.AudioURL("pd_1", domain.LocaleRu), "no Russian yet: silent, not Uzbek")
	assert.Empty(t, c.AudioURL("pd_1", domain.LocaleEn))
	assert.Empty(t, c.AudioURL("pd_2", domain.LocaleUzLatn))

	write(`{"pd_1-uz":"bbbb2222","pd_1-ru":"cccc3333"}`, now.Add(time.Minute))
	assert.Equal(t, "/medias/explainers/pd_1-uz.bbbb2222.m4a", c.AudioURL("pd_1", domain.LocaleUzLatn))
	assert.Equal(t, "/medias/explainers/pd_1-ru.cccc3333.m4a", c.AudioURL("pd_1", domain.LocaleRu))

	write(`{"pd_1-uz":`, now.Add(2*time.Minute))
	assert.Equal(t, "/medias/explainers/pd_1-uz.bbbb2222.m4a", c.AudioURL("pd_1", domain.LocaleUzLatn), "a broken file keeps the last good list")
}
