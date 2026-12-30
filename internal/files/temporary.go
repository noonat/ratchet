package files

import (
	"crypto/rand"
	"path"
	"strings"
)

// A random part is randomLength characters of the base32 alphabet, and
// randomGlob matches eight of them.
const (
	randomLength = 26
	randomChar   = "[A-Z2-7]"
	randomGlob   = randomChar + randomChar + randomChar + randomChar + randomChar + randomChar + randomChar + randomChar
)

// TemporaryGlob matches the name of a temporary file of Ratchet's,
// .<file name>.ratchet-<random>.tmp (CON-7). It is a glob both to path.Match and
// to git's glob pathspec. It matches the whole form of the random part, so that
// a user's file such as .notes.ratchet-ideas.tmp is left alone.
const TemporaryGlob = temporaryPrefix + "*" + temporaryMiddle +
	randomGlob + randomGlob + randomGlob + randomChar + randomChar + temporarySuffix

const (
	temporaryPrefix = "."
	temporaryMiddle = ".ratchet-"
	temporarySuffix = ".tmp"
)

// nameLimitBytes is the most bytes that the name of a file has.
const nameLimitBytes = 255

// temporaryName returns a new name for the temporary file of the file called
// name. A long name is cut, at a character, so that the result is not too long.
func temporaryName(name string) string {
	if keep := nameLimitBytes - len(temporaryPrefix+temporaryMiddle+temporarySuffix) - randomLength; len(name) > keep {
		// macOS refuses a name that is not UTF-8.
		name = strings.ToValidUTF8(name[:keep], "")
	}
	// rand.Text may return more in a later Go, and the glob has one length.
	return temporaryPrefix + name + temporaryMiddle + rand.Text()[:randomLength] + temporarySuffix
}

// IsTemporary reports whether a file of that name, without its folder, is a
// temporary file of Ratchet's.
func IsTemporary(name string) bool {
	// Match fails only for a bad pattern, and the pattern is a constant.
	matched, _ := path.Match(TemporaryGlob, name)
	return matched
}
