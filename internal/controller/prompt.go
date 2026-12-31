package controller

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/sprytnyk/loka/internal/repository"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
)

func readAnswers(ctx context.Context, stdin io.Reader) <-chan string {
	answers := make(chan string)
	go func() {
		defer close(answers)
		r := bufio.NewReader(stdin)
		for {
			line, err := readLine(r)
			if err != nil {
				return
			}
			select {
			case answers <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	return answers
}

// answerOffer asks whether to accept text or where to save files, and
// reports whether t was accepted. When ctx ends, it stops t and returns
// false for ok. While it waits, it prints whatever news returns above the
// prompt. news may be nil.
func answerOffer(ctx context.Context, s *service.Session, t *transfer.Transfer, answers <-chan string, stdout io.Writer, news func() []byte) (accepted, ok bool) {
	lastDestination := cmp.Or(s.LastDestination(), ".")
	prompt := "Accept text? [y/N] "
	if t.Kind != transfer.Text {
		prompt = fmt.Sprintf("Destination directory [%s] (Enter to use, n to decline): ", singleLine(lastDestination))
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	fmt.Fprint(stdout, prompt)
	for t.Status() == transfer.Waiting {
		select {
		case <-ctx.Done():
			t.Stop()
			return false, false
		case <-t.Context().Done():
			continue
		case <-ticker.C:
			if news == nil || t.Status() != transfer.Waiting {
				continue
			}
			b := news()
			if len(b) == 0 {
				continue
			}
			io.WriteString(stdout, clearPrompt(stdout))
			stdout.Write(b)
		case answer, answered := <-answers:
			destination, accept, err := parseAnswer(answer, answered, t.Kind, lastDestination)
			switch {
			case err != nil:
				fmt.Fprintln(stdout, err)
			case accept:
				if s.Accept(t, destination) {
					return true, true
				}
				continue
			default:
				if t.Decline() {
					fmt.Fprintln(stdout, "Declined.")
					return false, true
				}
				continue
			}
		}
		fmt.Fprint(stdout, prompt)
	}
	fmt.Fprintln(stdout)
	v := t.View()
	switch v.Status {
	case transfer.Accepted, transfer.Receiving, transfer.Complete:
		fmt.Fprintln(stdout, "Accepted in the browser.")
		return true, true
	case transfer.Failed:
		fmt.Fprintln(stdout, singleLine(v.Error)+".")
	default:
		fmt.Fprintln(stdout, "Transfer cancelled.")
	}
	return false, true
}

func parseAnswer(answer string, answered bool, kind transfer.Kind, lastDestination string) (string, bool, error) {
	if !answered {
		return "", false, nil
	}
	answer = strings.TrimSpace(answer)
	if kind == transfer.Text {
		switch strings.ToLower(answer) {
		case "n", "no", "":
			return "", false, nil
		case "y", "yes":
			return "", true, nil
		default:
			return "", false, errors.New("Answer yes or no.")
		}
	}
	if strings.EqualFold(answer, "n") {
		return "", false, nil
	}
	destination, err := repository.ExistingDir(cmp.Or(answer, lastDestination))
	return destination, err == nil, err
}
