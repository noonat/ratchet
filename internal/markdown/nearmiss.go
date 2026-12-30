package markdown

import "strings"

// NearMiss returns the known key that the unknown one was meant to be (FMT-2):
// one that is equal to it once case and separators are ignored, or else the one
// that the fewest edits turn it into, up to two. A tie goes to the first in
// known.
func NearMiss(key string, known []string) (string, bool) {
	return NearMissWithin(key, known, 2)
}

// NearMissWithin is NearMiss with the most edits given.
func NearMissWithin(key string, known []string, most int) (string, bool) {
	for _, k := range known {
		if Fold(k) == Fold(key) {
			return k, true
		}
	}
	best, fewest := "", most+1
	for _, k := range known {
		if n := edits(key, k); n < fewest {
			best, fewest = k, n
		}
	}
	return best, best != ""
}

var separators = strings.NewReplacer("_", "", "-", "", " ", "")

// Fold returns the key in lower case with no separators.
func Fold(key string) string {
	return separators.Replace(strings.ToLower(key))
}

// edits returns the number of characters to insert, delete or replace, and of
// neighboring pairs to swap, to turn a into b.
func edits(a, b string) int {
	from, to := []rune(a), []rune(b)
	// before is the row above previous, which a swap reaches back to.
	var before []int
	previous := make([]int, len(to)+1)
	for j := range previous {
		previous[j] = j
	}
	for i := 1; i <= len(from); i++ {
		row := make([]int, len(to)+1)
		row[0] = i
		for j := 1; j <= len(to); j++ {
			replaced := previous[j-1]
			if from[i-1] != to[j-1] {
				replaced++
			}
			row[j] = min(previous[j]+1, row[j-1]+1, replaced)
			if i > 1 && j > 1 && from[i-1] == to[j-2] && from[i-2] == to[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}
		before, previous = previous, row
	}
	return previous[len(to)]
}
