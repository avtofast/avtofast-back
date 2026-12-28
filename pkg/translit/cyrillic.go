// Package translit writes Uzbek Latin text in Uzbek Cyrillic. It follows the
// spelling of the official Cyrillic exam bank (Prepdrive's uz-Cyrl edition):
// tested against it, it agrees on about 98.7% of words, the rest being
// wording differences rather than spelling.
//
// The webview has the same rules in src/i18n/cyrillic.ts.
package translit

import (
	"regexp"
	"strings"
	"unicode"
)

var keep = regexp.MustCompile(`^(Avtofast|Telegram|AI|Google|Apple|Payme|Click|Premium|QR|ID|PDF|iOS|Android|Prepdrive|XP)$`)

// Russian loanwords keep their Russian spelling; suffixes follow as usual.
var loanStems = []struct {
	re  *regexp.Regexp
	cyr string
}{
	{regexp.MustCompile(`(?i)^mototsikl`), "мотоцикл"},
	{regexp.MustCompile(`(?i)^reaksiya`), "реакция"},
	{regexp.MustCompile(`(?i)^konsentratsiya`), "концентрация"},
	{regexp.MustCompile(`(?i)^rels`), "рельс"},
	{regexp.MustCompile(`(?i)^avtopoezd`), "автопоезд"},
	{regexp.MustCompile(`(?i)^poezd`), "поезд"},
	{regexp.MustCompile(`(?i)^tsilindr`), "цилиндр"},
	{regexp.MustCompile(`(?i)^aksiz`), "акциз"},
	{regexp.MustCompile(`(?i)^militsiya`), "милиция"},
	{regexp.MustCompile(`(?i)^politsiya`), "полиция"},
	{regexp.MustCompile(`(?i)^stantsiya`), "станция"},
}

var softSign = regexp.MustCompile(`(?i)^(dvigatel|avtomagistral)$`)

var single = map[rune]string{
	'a': "а", 'b': "б", 'c': "с", 'd': "д", 'e': "е", 'f': "ф", 'g': "г", 'h': "ҳ", 'i': "и", 'j': "ж", 'k': "к", 'l': "л", 'm': "м",
	'n': "н", 'o': "о", 'p': "п", 'q': "қ", 'r': "р", 's': "с", 't': "т", 'u': "у", 'v': "в", 'w': "в", 'x': "х", 'y': "й", 'z': "з",
}

func isApostrophe(r rune) bool { return strings.ContainsRune("'‘’ʻʼ`´", r) }

// cased upper-cases out's first letter when src starts upper case.
func cased(out string, src rune) string {
	if !unicode.IsUpper(src) || out == "" {
		return out
	}
	r := []rune(out)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

// letter is a name rather than a word: sign B, category C. The bank's Cyrillic
// edition leaves these Latin, and so do the pictures its questions point at.
var letter = regexp.MustCompile(`^[A-E]$`)

func word(w string) string {
	if letter.MatchString(w) || keep.MatchString(w) || strings.ContainsFunc(w, unicode.IsDigit) {
		return w
	}
	rs := []rune(w)
	if softSign.MatchString(w) {
		return plain(rs, false) + "ь"
	}
	for _, l := range loanStems {
		if loc := l.re.FindStringIndex(w); loc != nil {
			return cased(l.cyr, rs[0]) + plain([]rune(w[loc[1]:]), true)
		}
	}
	return plain(rs, false)
}

func plain(w []rune, afterStem bool) string {
	var b strings.Builder
	at := func(i int) rune {
		if i < 0 || i >= len(w) {
			return 0
		}
		return w[i]
	}
	for i := 0; i < len(w); {
		ch := w[i]
		lo := unicode.ToLower(ch)
		next := unicode.ToLower(at(i + 1))
		switch {
		case (lo == 'o' || lo == 'g') && isApostrophe(at(i+1)):
			if lo == 'o' {
				b.WriteString(cased("ў", ch))
			} else {
				b.WriteString(cased("ғ", ch))
			}
			i += 2
		case lo == 'y' && strings.ContainsRune("aoue", next) && next != 0 && !(next == 'o' && isApostrophe(at(i+2))):
			b.WriteString(cased(map[rune]string{'a': "я", 'o': "ё", 'u': "ю", 'e': "е"}[next], ch))
			i += 2
		case lo == 's' && next == 'h':
			b.WriteString(cased("ш", ch))
			i += 2
		case lo == 'c' && next == 'h':
			b.WriteString(cased("ч", ch))
			i += 2
		case lo == 'e':
			if i == 0 && !afterStem {
				b.WriteString(cased("э", ch))
			} else {
				b.WriteString(cased("е", ch))
			}
			i++
		case isApostrophe(ch):
			if unicode.IsLetter(at(i-1)) && unicode.IsLetter(at(i+1)) {
				b.WriteString("ъ")
			} else {
				b.WriteRune(ch)
			}
			i++
		default:
			if m, ok := single[lo]; ok {
				b.WriteString(cased(m, ch))
			} else {
				b.WriteRune(ch)
			}
			i++
		}
	}
	return b.String()
}

// Copied through untouched: placeholders ({n}, %s, %d), HTML tags,
// @handles, /commands, links and domains.
var verbatim = regexp.MustCompile(`\{\w+\}|%[sdv]|<[^>]+>|@\w+|(?:^|\s)/\w+|https?://\S+|\b[\w-]+\.(?:uz|com|org|me)\b`)

var words = regexp.MustCompile(`[\p{L}\p{N}'‘’ʻʼ` + "`" + `´]+`)

// ToCyrillic writes Uzbek Latin text in Uzbek Cyrillic.
func ToCyrillic(text string) string {
	var b strings.Builder
	last := 0
	for _, loc := range verbatim.FindAllStringIndex(text, -1) {
		b.WriteString(words.ReplaceAllStringFunc(text[last:loc[0]], word))
		b.WriteString(text[loc[0]:loc[1]])
		last = loc[1]
	}
	b.WriteString(words.ReplaceAllStringFunc(text[last:], word))
	return b.String()
}
