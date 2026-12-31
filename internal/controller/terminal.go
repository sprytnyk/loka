package controller

import (
	"bufio"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
)

// escapeTerminalControls lets the terminal show incoming text without
// interpreting it as commands. Keep tabs and line breaks for readability.
func escapeTerminalControls(text string) string {
	var display strings.Builder
	display.Grow(len(text))
	for _, r := range text {
		if !unicode.IsControl(r) || r == '\n' || r == '\t' {
			display.WriteRune(r)
		} else {
			quoted := strconv.QuoteRune(r)
			display.WriteString(quoted[1 : len(quoted)-1])
		}
	}
	return display.String()
}

// maxAnswer is how much of a line readLine keeps, well past the longest
// path a system allows.
const maxAnswer = 64 << 10

// readLine reads a line of any length, keeping at most maxAnswer bytes of
// it. A longer line is then an answer like any other, which fails as a
// directory, rather than the end of all answers.
func readLine(r *bufio.Reader) (string, error) {
	var line []byte
	for {
		part, more, err := r.ReadLine()
		if err != nil {
			return "", err
		}
		line = append(line, part[:min(len(part), maxAnswer-len(line))]...)
		if !more {
			return string(line), nil
		}
	}
}

// clearPrompt returns the characters that remove the open prompt from its
// line, so news can print there. On a terminal, they erase the line.
// Elsewhere, a line break starts the news on the next line. On a terminal,
// letters the person typed but didn't send disappear from view, but Enter
// still sends them.
func clearPrompt(stdout io.Writer) string {
	if f, ok := stdout.(*os.File); ok && isTerminal(f) && os.Getenv("TERM") != "dumb" {
		return "\r\x1b[K"
	}
	return "\n"
}

// skipStaleAnswer drops an early answer typed at the terminal. A pipe or
// file can supply each answer ahead of its prompt.
func skipStaleAnswer(stdin io.Reader, answers <-chan string) {
	f, ok := stdin.(*os.File)
	if !ok || !isTerminalInput(f) {
		return
	}
	select {
	case <-answers:
	default:
	}
}

func displayPeerName(name string) string {
	if name == "" {
		return "Unnamed device"
	}
	return singleLine(name)
}

func singleLine(name string) string {
	if strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return strconv.Quote(name)
	}
	return name
}
