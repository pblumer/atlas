//go:build survey

package conformance

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// TestSurveyAtlas is atlas's harness for the engine survey (survey/README.md). It is
// not a test of atlas: it asserts nothing about what the engine does. It reads the plan
// that scripts/engine_survey.py wrote (ATLAS_SURVEY_PLAN), runs every case of it and
// writes what it observed (ATLAS_SURVEY_OUT) in the survey's line format. It lives in
// this package, behind the `survey` build tag, because it needs the driver and the
// state store between two steps, which Run does not expose.
func TestSurveyAtlas(t *testing.T) {
	planPath, outPath := os.Getenv("ATLAS_SURVEY_PLAN"), os.Getenv("ATLAS_SURVEY_OUT")
	if planPath == "" || outPath == "" {
		t.Skip("ATLAS_SURVEY_PLAN and ATLAS_SURVEY_OUT are not set; run scripts/engine_survey.py --run atlas")
	}
	plan, err := os.Open(planPath)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()

	var out bytes.Buffer
	fmt.Fprintf(&out, "@engine atlas\n@runtime in-process engine, conformance driver\n")
	var c *surveyCase
	scan := bufio.NewScanner(plan)
	for scan.Scan() {
		word, rest, _ := strings.Cut(scan.Text(), " ")
		switch word {
		case "case":
			f := strings.SplitN(rest, " ", 3)
			if len(f) != 3 {
				t.Fatalf("plan: malformed case line %q", scan.Text())
			}
			c = &surveyCase{id: f[0], modelPath: f[2]}
		case "watch":
			c.watch = strings.Split(rest, ",")
		case "step":
			c.steps = append(c.steps, rest)
		case "endcase":
			c.run(&out, filepath.Join(t.TempDir(), c.id))
		case "":
		default:
			t.Fatalf("plan: unknown directive %q", scan.Text())
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outPath, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

type surveyCase struct {
	id        string
	modelPath string
	watch     []string
	steps     []string
}

// surveyLine keeps a message on one line of the output.
func surveyLine(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}

func (c *surveyCase) run(out *bytes.Buffer, dir string) {
	fmt.Fprintf(out, "@case %s\n", c.id)
	defer fmt.Fprintf(out, "@endcase\n")

	xml, err := os.ReadFile(c.modelPath)
	if err != nil {
		fmt.Fprintf(out, "@deploy refused %s\n", surveyLine(err))
		return
	}
	defs, err := compiler.ParseAll(defKey, 1, bytes.NewReader(xml))
	if err != nil {
		fmt.Fprintf(out, "@deploy refused %s\n", surveyLine(err))
		return
	}
	root, err := pickRoot(defs, "")
	if err != nil {
		fmt.Fprintf(out, "@deploy refused %s\n", surveyLine(err))
		return
	}
	fmt.Fprintf(out, "@deploy ok\n")

	log, store, err := openStores(dir)
	if err != nil {
		fmt.Fprintf(out, "@start raised %s\n", surveyLine(err))
		return
	}
	defer closeStores(log, store)
	clock := &driverClock{}
	p := engine.New(1, log, store, clock)
	deployAll(p, defs, root)
	if err := p.Recover(); err != nil {
		fmt.Fprintf(out, "@start raised %s\n", surveyLine(err))
		return
	}
	d := &driver{p: p, store: store, cp: root, clock: clock, deployables: defs}
	if err := d.begin(Start{}); err != nil {
		fmt.Fprintf(out, "@start raised %s\n", surveyLine(err))
		return
	}
	fmt.Fprintf(out, "@start ok\n")

	for _, step := range c.steps {
		verb, arg, _ := strings.Cut(step, " ")
		var err error
		switch verb {
		case "observe":
			err = c.observe(out, arg, store, root)
		case "complete":
			err = d.apply(Complete(arg))
		case "timer":
			// The survey's timers are 30 seconds; the driver's clock is moved past them.
			err = d.apply(Wait(31 * time.Second))
		default:
			err = fmt.Errorf("unknown step")
		}
		if err != nil {
			fmt.Fprintf(out, "@stepfail %s :: %s\n", step, surveyLine(err))
		}
	}
}

// observe writes how often each watched element was entered, whether the instance has
// ended and how many incidents are open.
func (c *surveyCase) observe(out *bytes.Buffer, label string, store *state.Store, root *compiler.CompiledProcess) error {
	got, err := capture(store, root)
	if err != nil {
		return err
	}
	visits := con2Visits(got.Path)
	incidents := 0
	if err := store.Incidents(func(uint64, *model.IncidentValue) error { incidents++; return nil }); err != nil {
		return err
	}
	ended := got.State == model.PICompleted || got.State == model.PITerminated
	fmt.Fprintf(out, "@observe %s ended=%t incidents=%d", label, ended, incidents)
	for _, id := range c.watch {
		fmt.Fprintf(out, " %s=%d", id, visits[id])
	}
	fmt.Fprintln(out)
	return nil
}
