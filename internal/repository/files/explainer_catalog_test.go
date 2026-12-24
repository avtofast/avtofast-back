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

func TestExplainerCatalogAudio(t *testing.T) {
	dir := t.TempDir()
	c := NewExplainerCatalog(dir)
	assert.Empty(t, c.AudioURL("pd_1", domain.LocaleUzLatn), "nothing published yet")

	path := filepath.Join(dir, "explainers", "audio.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	write := func(s string, at time.Time) {
		require.NoError(t, os.WriteFile(path, []byte(s), 0o644))
		require.NoError(t, os.Chtimes(path, at, at))
		c.audio.checked = time.Time{}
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

func TestExplainerCatalogVideo(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "explainers", "video.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(`{"pd_1-uz":"aaaa1111","pd_2-uz":"bbbb2222","pd_2-oz":"cccc3333"}`), 0o644))
	c := NewExplainerCatalog(dir)

	assert.Equal(t, "/medias/explainers/pd_1-uz.aaaa1111.mp4", c.VideoURL("pd_1", domain.LocaleUzLatn))
	assert.Equal(t, "/medias/explainers/pd_1-uz.aaaa1111.mp4", c.VideoURL("pd_1", domain.LocaleUzCyrl), "the Latin film until there is a Cyrillic one")
	assert.Equal(t, "/medias/explainers/pd_2-oz.cccc3333.mp4", c.VideoURL("pd_2", domain.LocaleUzCyrl))
	assert.Empty(t, c.VideoURL("pd_1", domain.LocaleRu), "no Russian film yet: none, not the Uzbek one")
	assert.Empty(t, c.AudioURL("pd_1", domain.LocaleUzLatn), "a film is not a recording")
}
