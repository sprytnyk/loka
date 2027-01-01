//go:build !unix

package transfer

import "math"

const holdsFiles = false

func openFileLimit() int { return math.MaxInt32 }
