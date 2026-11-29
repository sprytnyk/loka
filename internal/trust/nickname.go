package trust

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
)

// Nickname is a two-word name for the device with this ID, such as
// red-fox, easier to type than the ID. It comes from the ID alone, so it
// stays the same across scans, renames and other devices. Rarely, two
// devices get the same one.
func Nickname(id string) string {
	sum := sha256.Sum256([]byte(id))
	a := binary.BigEndian.Uint32(sum[0:4]) % uint32(len(adjectives))
	b := binary.BigEndian.Uint32(sum[4:8]) % uint32(len(animals))
	return adjectives[a] + "-" + animals[b]
}

// MatchesID says whether s names the device with this ID, by its full ID
// or its nickname in any case.
func MatchesID(id, s string) bool {
	return s != "" && (id == s || strings.EqualFold(Nickname(id), s))
}

// Short words, easy to say and type.
var adjectives = []string{
	"amber", "bold", "brave", "breezy", "bright", "brisk", "calm", "clever",
	"cosy", "crisp", "curly", "dapper", "dusty", "eager", "fancy", "fast",
	"fluffy", "frosty", "fuzzy", "gentle", "giddy", "glad", "golden", "grand",
	"green", "happy", "hasty", "honest", "humble", "icy", "jolly", "keen",
	"kind", "lively", "lucky", "mellow", "merry", "mighty", "misty", "modest",
	"nimble", "noble", "olive", "orange", "plucky", "polite", "proud", "purple",
	"quick", "quiet", "rapid", "red", "rosy", "rusty", "shiny", "silver",
	"sleepy", "snowy", "sunny", "swift", "tidy", "tiny", "velvet", "witty",
}

var animals = []string{
	"badger", "beaver", "bison", "camel", "cat", "cobra", "crane", "crow",
	"deer", "dingo", "dolphin", "duck", "eagle", "falcon", "ferret", "finch",
	"fox", "frog", "gecko", "goat", "goose", "hare", "hawk", "hedgehog",
	"heron", "horse", "ibis", "koala", "lemur", "lion", "llama", "lynx",
	"magpie", "marten", "mole", "moose", "mouse", "newt", "otter", "owl",
	"panda", "parrot", "pelican", "penguin", "pony", "puffin", "quail", "rabbit",
	"raccoon", "raven", "robin", "salmon", "seal", "sheep", "sloth", "sparrow",
	"squid", "stork", "swan", "tiger", "toad", "turtle", "walrus", "wombat",
}
