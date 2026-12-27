package denycommit

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/Che4ter/agent-buenzli/stacks/rust/hooks/cargoproj"
)

const (
	// maxText is the longest text of one error in a message (unit: characters).
	maxText = 300
	// maxThrough is how many packages the way to a crate names (count).
	maxThrough = 5
)

// report is what cargo-deny printed with --format json, which it writes to stderr.
type report struct {
	errors   []denyError // the diagnostics of severity error, each once, in the order of their texts
	finished bool        // the summary came: every check ran to its end
	mistakes []mistake   // when cargo-deny refused its configuration: what is wrong in it (errors is empty)
	// failed is, without a summary, what stopped it: its log messages of level ERROR, each with
	// cargo's own text at the start of a line, and the lines that are no JSON (cargo's or rustup's).
	failed string
}

// denyError is one error: its text and how the crate gets into the workspace ("" when it is a
// member or not known). id tells it from every other error: all that cargo-deny says of it, where
// text is cut and leaves details out.
type denyError struct{ text, through, id string }

// mistake is one error in the configuration: its line, what stands there and what is wrong with it.
type mistake struct {
	line       int
	span, text string
}

// message is one line of the output (serde types of cargo-deny 0.22.3, src/diag.rs and
// src/cargo-deny/common.rs).
type message struct {
	Type   string `json:"type"` // "diagnostic", "log" or "summary"
	Fields struct {
		Code     string   `json:"code"`
		Severity string   `json:"severity"`
		Message  string   `json:"message"`
		Labels   []label  `json:"labels"`
		Notes    []string `json:"notes"`
		Graphs   []node   `json:"graphs"`
		Level    string   `json:"level"` // of a log line
	} `json:"fields"`
}

type label struct {
	Message string `json:"message"`
	Span    string `json:"span"`
	Line    int    `json:"line"`
}

// node is a crate and the packages that depend on it. Between the two may lie the feature that they
// switch on, a node with an empty Krate.
type node struct {
	Krate struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"Krate"`
	Parents []node `json:"parents"`
}

// decode reads the output of cargo-deny.
func decode(stderr []byte) report {
	var rep report
	var failed []string
	var mistakes []mistake
	refused := false
	for line := range bytes.Lines(stderr) {
		line = bytes.TrimRight(line, "\r\n")
		var m message
		if err := json.Unmarshal(line, &m); err != nil {
			failed = append(failed, string(line))
			continue
		}
		f := m.Fields
		switch {
		case m.Type == "summary":
			rep.finished = true
		case m.Type == "log" && f.Level == "ERROR":
			failed = append(failed, cargoText(f.Message))
			// "failed to deserialize config from '…'", "failed to validate configuration file …"
			refused = refused || strings.HasPrefix(f.Message, "failed to ") && strings.Contains(f.Message, " config")
		case m.Type == "diagnostic" && f.Severity == "error":
			e := errorOf(m)
			if !slices.ContainsFunc(rep.errors, func(o denyError) bool { return o.id == e.id }) {
				rep.errors = append(rep.errors, e)
			}
			mistakes = append(mistakes, mistakeOf(m))
		}
	}
	// The checks run in parallel, so the order of the lines changes from run to run.
	slices.SortFunc(rep.errors, func(a, b denyError) int { return cmp.Or(cmp.Compare(a.text, b.text), cmp.Compare(a.id, b.id)) })
	if !rep.finished {
		rep.failed = strings.Join(failed, "\n")
		if refused {
			rep.errors, rep.mistakes = nil, mistakes
		}
	}
	return rep
}

// mistakeOf reads an error in the configuration. Its first label says where it is, and for some
// also what is wrong.
func mistakeOf(m message) mistake {
	f := m.Fields
	var at label
	if len(f.Labels) > 0 {
		at = f.Labels[0]
	}
	return mistake{line: at.Line, span: at.Span, text: cmp.Or(f.Message, at.Message, f.Code)}
}

// cargoText is a log message with the error of cargo that it holds at the start of a line, as cargo
// prints it; else the message as an error.
func cargoText(message string) string {
	const mark = "error: "
	if at := strings.Index(message, mark); at >= 0 {
		message = message[at:]
	}
	for strings.HasPrefix(message, mark) { // "… exited with an error: error: …"
		message = message[len(mark):]
	}
	return mark + message
}

func errorOf(m message) denyError {
	f := m.Fields
	text := cmp.Or(f.Code, "error") + ": "
	through := ""
	if len(f.Graphs) > 0 {
		k := f.Graphs[0].Krate
		if !strings.Contains(f.Message, k.Name+" = "+k.Version) && !strings.Contains(f.Message, "'"+k.Name+"'") {
			text += k.Name + " " + k.Version + ": "
		}
		if len(f.Graphs) == 1 {
			through = wayTo(f.Graphs[0])
		}
	}
	text += f.Message
	id := []string{text}
	for _, g := range f.Graphs {
		id = append(id, g.Krate.Name, g.Krate.Version)
	}
	for _, l := range f.Labels {
		id = append(id, l.Message, l.Span)
	}
	id = append(id, f.Notes...)
	if d := details(m); len(d) > 0 {
		text += " (" + strings.Join(d, "; ") + ")"
	}
	return denyError{text: cargoproj.OneLine(text, maxText), through: cargoproj.OneLine(through, maxText), id: strings.Join(id, "\n")}
}

// details is what the labels and the graphs add to the message of an error: the versions of a
// duplicate, the license that was rejected, the source, the reason that the configuration gives, and
// from the notes the file or the feature that the error is about.
func details(m message) []string {
	f := m.Fields
	var out []string
	if f.Code == "duplicate" {
		for _, g := range f.Graphs {
			out = append(out, g.Krate.Version)
		}
		return []string{strings.Join(out, ", ")}
	}
	for _, l := range f.Labels {
		rejected, isRejected := strings.CutPrefix(l.Message, "rejected: ")
		switch {
		case isRejected:
			out = append(out, l.Span+": "+rejected)
		case l.Message == "reason":
			out = append(out, "reason: "+l.Span)
		case f.Code == "source-not-allowed", f.Code == "wildcard", f.Code == "unused-workspace-dependency":
			out = append(out, l.Span)
		}
	}
	for _, n := range f.Notes {
		if strings.HasPrefix(n, "path = ") || strings.HasPrefix(n, "error = ") || strings.HasSuffix(n, "but not explicitly allowed") {
			out = append(out, n)
		}
	}
	return out
}

// wayTo is one chain of packages from the workspace down to the parent of n, at most maxThrough of
// them, from the top.
func wayTo(n node) string {
	var names []string
	for len(n.Parents) > 0 {
		n = n.Parents[0]
		if n.Krate.Name != "" {
			names = append(names, n.Krate.Name)
		}
	}
	slices.Reverse(names)
	if len(names) > maxThrough {
		names = append(names[:maxThrough-1:maxThrough-1], "…", names[len(names)-1])
	}
	return strings.Join(names, " > ")
}
