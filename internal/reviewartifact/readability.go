package reviewartifact

import (
	"math"
	"strings"
	"unicode"
)

const ReadabilityGradeCeiling = 8.0

func GradeLevel(text string) float64 {
	words, syllables, sentences := countProse(text)
	if words == 0 {
		return 0
	}
	if sentences == 0 {
		sentences = 1
	}
	grade := 0.39*(float64(words)/float64(sentences)) + 11.8*(float64(syllables)/float64(words)) - 15.59
	return math.Round(grade*100) / 100
}

func Readable(text string) bool {
	return GradeLevel(text) <= ReadabilityGradeCeiling
}

func isProseSentenceEnd(r rune) bool {
	switch r {
	case '.', '!', '?', '…', ';', ':', '\n', '\r':
		return true
	}
	return false
}

func isProseWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func countProse(text string) (words, syllables, sentences int) {
	var token strings.Builder
	sentenceHasWord := false
	flush := func() {
		if token.Len() == 0 {
			return
		}
		words++
		syllables += countSyllables(token.String())
		token.Reset()
		sentenceHasWord = true
	}
	endSentence := func() {
		if sentenceHasWord {
			sentences++
			sentenceHasWord = false
		}
	}
	for _, r := range text {
		switch {
		case isProseWordRune(r):
			token.WriteRune(unicode.ToLower(r))
		case isProseSentenceEnd(r):
			flush()
			endSentence()
		default:
			flush()
		}
	}
	flush()
	endSentence()
	return words, syllables, sentences
}

const proseVowels = "aeiouy"

func proseIsVowel(b byte) bool {
	return strings.IndexByte(proseVowels, b) >= 0
}

func countSyllables(word string) int {
	groups := 0
	prevVowel := false
	for i := 0; i < len(word); i++ {
		v := proseIsVowel(word[i])
		if v && !prevVowel {
			groups++
		}
		prevVowel = v
	}
	if groups == 0 {
		return 1
	}
	if groups > 1 {
		switch {
		case strings.HasSuffix(word, "le") && len(word) > 2 && !proseIsVowel(word[len(word)-3]):
		case strings.HasSuffix(word, "e"):
			groups--
		case strings.HasSuffix(word, "ed") && !strings.HasSuffix(word, "ted") && !strings.HasSuffix(word, "ded"):
			groups--
		}
	}
	if groups < 1 {
		groups = 1
	}
	return groups
}
