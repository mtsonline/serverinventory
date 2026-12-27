// Modelbench measures how well and how fast a model answers the examples in
// internal/model/testdata/examples.json:
//
//	go run ./tools/modelbench -socket /run/model/model.sock [-v]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/model"
)

func main() {
	socket := flag.String("socket", "", "socket of the model")
	file := flag.String("examples", "internal/model/testdata/examples.json", "examples")
	verbose := flag.Bool("v", false, "show every difference")
	wait := flag.Duration("wait", 0, "wait for the model to load")
	precision := flag.Int("precision", 0, "fail when fewer percent of the answers are right")
	recall := flag.Int("recall", 0, "fail when fewer percent of what is there are found")
	flag.Parse()
	if err := run(*socket, *file, *verbose, *wait, *precision, *recall); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(socket, file string, verbose bool, wait time.Duration, precision, recall int) error {
	b, err := os.ReadFile(file) // #nosec G304 -- named by the person at the command line
	if err != nil {
		return err
	}
	var examples []struct {
		ID string `json:"id"`
		model.Passage
		Want []model.Answer `json:"want"`
	}
	if err := json.Unmarshal(b, &examples); err != nil {
		return err
	}
	c := model.New(socket)
	name, err := c.Name(context.Background())
	for end := time.Now().Add(wait); err != nil && time.Now().Before(end); name, err = c.Name(context.Background()) {
		time.Sleep(time.Second)
	}
	if err != nil {
		return err
	}
	fmt.Println(name)
	type score struct{ hit, wrong, missed int }
	by := map[string]*score{}
	count := func(k string) *score {
		if by[k] == nil {
			by[k] = &score{}
		}
		return by[k]
	}
	var times []time.Duration
	for n, e := range examples {
		start := time.Now()
		got, err := c.Ask(context.Background(), e.Passage)
		if err != nil {
			return fmt.Errorf("%s: %w", e.ID, err)
		}
		if n > 0 { // the first one also reads the instructions
			times = append(times, time.Since(start))
		}
		lang := e.ID[:2]
		var wrong, missed []model.Answer
		used := make([]bool, len(got))
		for _, w := range e.Want {
			n := slices.IndexFunc(got, func(a model.Answer) bool {
				return a.Thing == w.Thing && a.What == w.What && slices.ContainsFunc(strings.Split(w.Quote, "|"), func(q string) bool { return strings.Contains(a.Quote, q) || strings.Contains(q, a.Quote) })
			})
			if n < 0 {
				missed = append(missed, w)
				continue
			}
			used[n] = true
			for _, k := range []string{"all", lang, w.What} {
				count(k).hit++
			}
		}
		for i, a := range got {
			if !used[i] {
				wrong = append(wrong, a)
			}
		}
		for _, w := range missed {
			for _, k := range []string{"all", lang, w.What} {
				count(k).missed++
			}
		}
		for _, w := range wrong {
			for _, k := range []string{"all", lang, w.What} {
				count(k).wrong++
			}
		}
		if verbose && len(wrong)+len(missed) > 0 {
			fmt.Printf("%s %.150q\n   wrong  %+v\n   missed %+v\n", e.ID, e.Text, wrong, missed)
		}
	}
	slices.Sort(times)
	for _, k := range append([]string{"all", "de", "en"}, model.Whats...) {
		s := count(k)
		fmt.Printf("%-10s right %3d  wrong %3d  missed %3d\n", k, s.hit, s.wrong, s.missed)
	}
	fmt.Printf("time       median %s  longest %s\n", times[len(times)/2].Round(time.Millisecond), times[len(times)-1].Round(time.Millisecond))
	if s := count("all"); s.hit*100 < precision*(s.hit+s.wrong) || s.hit*100 < recall*(s.hit+s.missed) {
		return fmt.Errorf("worse than %d percent right or %d percent found", precision, recall)
	}
	return nil
}
