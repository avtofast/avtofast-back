// Package files reads content that is published as files next to the media.
package files

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/avtofast/avtofast-back/internal/domain"
)

const (
	explainerDir = "explainers"
	catalogFile  = "audio.json"
	// recheckEvery limits how often the file is looked at.
	recheckEvery = 30 * time.Second
)

// AudioCatalog knows which questions have a spoken explanation. The list is a
// file, {"pd_1-uz": "1f3a9c20"}, published together with the recordings, so new
// ones appear without a database change or a restart. The value is a hash of
// the recording and part of its file name: media is cached for a month, and a
// recording made again has to get another address.
type AudioCatalog struct {
	path string

	mu      sync.Mutex
	hashes  map[string]string
	modTime time.Time
	checked time.Time
}

func NewAudioCatalog(uploadsDir string) *AudioCatalog {
	return &AudioCatalog{path: filepath.Join(uploadsDir, explainerDir, catalogFile)}
}

// AudioURL is the recording for a question in the learner's language, or "".
func (c *AudioCatalog) AudioURL(questionID, locale string) string {
	lang := domain.SpokenLanguage(locale)
	if lang == "" {
		return ""
	}
	name := questionID + "-" + lang
	hash := c.current()[name]
	if hash == "" {
		return ""
	}
	return domain.PublicMediaPath(explainerDir + "/" + name + "." + hash + ".m4a")
}

// current returns the list, read again when the file has changed. A file that
// is missing or broken leaves the last good list in place.
func (c *AudioCatalog) current() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.checked) < recheckEvery {
		return c.hashes
	}
	c.checked = time.Now()
	info, err := os.Stat(c.path)
	if err != nil || info.ModTime().Equal(c.modTime) {
		return c.hashes
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		return c.hashes
	}
	var hashes map[string]string
	if json.Unmarshal(raw, &hashes) != nil {
		return c.hashes
	}
	c.hashes, c.modTime = hashes, info.ModTime()
	return c.hashes
}
