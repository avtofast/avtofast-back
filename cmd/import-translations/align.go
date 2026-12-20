package main

import (
	"strings"
	"unicode"
)

// Prepdrive keeps each language as a separate question whose options were
// typed in their own order, with nothing linking an option to its
// counterpart. align pairs them up: it returns perm with perm[i] = the index
// in b of the option that means a[i], chosen to maximise the summed
// similarity, with the correct answer always paired with the correct answer.
// Ties go to keeping the order, which is how most were entered.
func align(a, b []string, correctA, correctB int, sim func(x, y string) float64) []int {
	n := len(a)
	if n != len(b) || n == 0 || n > 8 {
		return nil
	}
	score := make([][]float64, n)
	for i := range a {
		score[i] = make([]float64, n)
		for j := range b {
			score[i][j] = sim(a[i], b[j])
			if i == j {
				score[i][j] += 0.001
			}
		}
	}
	best, bestScore := []int(nil), -1.0
	perm := make([]int, n)
	used := make([]bool, n)
	var walk func(i int, total float64)
	walk = func(i int, total float64) {
		if i == n {
			if total > bestScore {
				bestScore = total
				best = append([]int(nil), perm...)
			}
			return
		}
		for j := 0; j < n; j++ {
			if used[j] || (i == correctA) != (j == correctB) {
				continue
			}
			used[j], perm[i] = true, j
			walk(i+1, total+score[i][j])
			used[j] = false
		}
	}
	walk(0, 0)
	return best
}

// cyrToLat transliterates Uzbek Cyrillic to Latin closely enough to compare.
var cyrToLat = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo", 'ж': "j", 'з': "z", 'и': "i", 'й': "y",
	'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f",
	'х': "x", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "sh", 'ъ': "'", 'ы': "i", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
	'ў': "o'", 'қ': "q", 'ғ': "g'", 'ҳ': "h",
}

// Cyrillic letters standing in for the Latin labels A–E of a picture
// ("А ва В" means A and B).
var labelLookalike = map[string]string{"а": "a", "в": "b", "с": "c", "д": "d", "е": "e"}

// latinKey turns Uzbek text in either script into a comparable form.
func latinKey(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !isApostrophe(r) }) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		if l, ok := labelLookalike[tok]; ok {
			b.WriteString(l)
			continue
		}
		for _, r := range tok {
			if isApostrophe(r) {
				b.WriteByte('\'')
			} else if l, ok := cyrToLat[r]; ok {
				b.WriteString(l)
			} else {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func isApostrophe(r rune) bool {
	switch r {
	case '\'', '‘', '’', 'ʻ', 'ʼ', '`', '´':
		return true
	}
	return false
}

// textSim compares two Uzbek strings, whatever their script: Dice
// coefficient over character bigrams.
func textSim(x, y string) float64 {
	return dice(bigrams(latinKey(x)), bigrams(latinKey(y)))
}

func bigrams(s string) map[string]int {
	r := []rune(" " + s + " ")
	m := map[string]int{}
	for i := 0; i+1 < len(r); i++ {
		m[string(r[i:i+2])]++
	}
	return m
}

func dice(a, b map[string]int) float64 {
	total, common := 0, 0
	for k, n := range a {
		total += n
		if m := b[k]; m > 0 {
			common += min(n, m)
		}
	}
	for _, n := range b {
		total += n
	}
	if total == 0 {
		return 0
	}
	return 2 * float64(common) / float64(total)
}

// markerSim compares texts in different languages by what survives
// translation: numbers ("60", "3.27", "1,5") and Latin labels ("A", "M1").
func markerSim(x, y string) float64 {
	a, b := markers(x), markers(y)
	if len(a) == 0 && len(b) == 0 {
		return 0
	}
	common := 0
	for k := range a {
		if b[k] {
			common++
		}
	}
	return 2 * float64(common) / float64(len(a)+len(b))
}

func markers(s string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != ','
	}) {
		tok = strings.Trim(tok, ".,")
		if tok == "" {
			continue
		}
		hasDigit := strings.ContainsFunc(tok, unicode.IsDigit)
		lower := strings.ToLower(tok)
		switch {
		case hasDigit:
			out[strings.ReplaceAll(lower, ",", ".")] = true
		case len([]rune(tok)) <= 2 && unicode.IsUpper([]rune(tok)[0]):
			// A single capital is a picture label; Cyrillic А/В/С stand in for it.
			if l, ok := labelLookalike[lower]; ok {
				lower = l
			}
			out[lower] = true
		}
	}
	return out
}
