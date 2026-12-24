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
	// recheckEvery limits how often a list is looked at.
	recheckEvery = 30 * time.Second
)

// ExplainerCatalog knows which questions have a spoken or a filmed
// explanation. Each kind has its list, a file published together with the
// media, so new ones appear without a database change or a restart.
type ExplainerCatalog struct {
	audio, video published
}

func NewExplainerCatalog(uploadsDir string) *ExplainerCatalog {
	dir := filepath.Join(uploadsDir, explainerDir)
	return &ExplainerCatalog{
		audio: published{path: filepath.Join(dir, "audio.json"), ext: ".m4a"},
		video: published{path: filepath.Join(dir, "video.json"), ext: ".mp4"},
	}
}

// AudioURL is the recording for a question in the learner's language, or "".
func (c *ExplainerCatalog) AudioURL(questionID, locale string) string {
	lang := domain.SpokenLanguage(locale)
	if lang == "" {
		return ""
	}
	return c.audio.url(questionID + "-" + lang)
}

// VideoURL is the film for a question in the learner's language, or "".
func (c *ExplainerCatalog) VideoURL(questionID, locale string) string {
	for _, lang := range domain.FilmedLanguages(locale) {
		if url := c.video.url(questionID + "-" + lang); url != "" {
			return url
		}
	}
	return ""
}

// published is one list, {"pd_1-uz": "1f3a9c20"}. The value is a hash of the
// file and part of its name: media is cached for a month, and a recording made
// again has to get another address.
type published struct {
	path, ext string

	mu      sync.Mutex
	hashes  map[string]string
	modTime time.Time
	checked time.Time
}

func (p *published) url(name string) string {
	hash := p.current()[name]
	if hash == "" {
		return ""
	}
	return domain.PublicMediaPath(explainerDir + "/" + name + "." + hash + p.ext)
}

// current returns the list, read again when the file has changed. A file that
// is missing or broken leaves the last good list in place.
func (p *published) current() map[string]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.checked) < recheckEvery {
		return p.hashes
	}
	p.checked = time.Now()
	info, err := os.Stat(p.path)
	if err != nil || info.ModTime().Equal(p.modTime) {
		return p.hashes
	}
	raw, err := os.ReadFile(p.path)
	if err != nil {
		return p.hashes
	}
	var hashes map[string]string
	if json.Unmarshal(raw, &hashes) != nil {
		return p.hashes
	}
	p.hashes, p.modTime = hashes, info.ModTime()
	return p.hashes
}
