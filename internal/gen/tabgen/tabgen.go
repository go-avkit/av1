// Package tabgen extracts constant tables from the text rendering of the AV1
// Bitstream & Decoding Process Specification and emits them as Go source.
//
// Only the specification text is read. Table shapes come from the brace
// nesting of the table body, never from the symbolic dimension names in the
// declaration, so a wrong constant cannot silently change a shape.
package tabgen

import (
	"fmt"
	"regexp"
	"strings"
)

// Table is one extracted table.
type Table struct {
	Name  string   // as written in the specification, e.g. Default_Skip_Cdf
	Dims  []int    // outermost first
	Elems []string // row-major element expressions, comments removed
}

var (
	furniture  = regexp.MustCompile(`^\s*(Section: .*Page \d+ of \d+\s*|AV1 Bitstream & Decoding Process Specification\s*)$`)
	lineComent = regexp.MustCompile(`//.*$`)
)

// Lines splits spec text into lines with page furniture removed.
func Lines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if furniture.MatchString(l) {
			continue
		}
		out = append(out, lineComent.ReplaceAllString(l, ""))
	}
	return out
}

type node struct {
	leaf     []string
	children []*node
}

// Fix is a documented repair of a typo in the specification text. Old is a
// regular expression that must match the table body exactly once.
type Fix struct{ Old, New string }

var twoWords = regexp.MustCompile(`^\w+\s+\w+$`)

// Extract finds the first definition of name in lines and parses its body.
// Each fix is applied to the body before parsing; a fix that does not match
// exactly once is an error, so a fixed spec cannot be patched silently.
func Extract(lines []string, name string, fixes ...Fix) (*Table, error) {
	re := regexp.MustCompile(`^\s*` + regexp.QuoteMeta(name) + `\s*\[`)
	start := -1
	for i, l := range lines {
		if re.MatchString(l) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, fmt.Errorf("tabgen: table %s not found", name)
	}
	// Gather text from the declaration until the braces close.
	var sb strings.Builder
	for i := start; i < len(lines); i++ {
		sb.WriteString(lines[i])
		sb.WriteByte('\n')
		if i-start > 3000 {
			return nil, fmt.Errorf("tabgen: table %s unterminated", name)
		}
		s := sb.String()
		eq := strings.Index(s, "=")
		if eq < 0 {
			continue
		}
		body := s[eq+1:]
		if d, ok := balanced(body); ok && d {
			for _, f := range fixes {
				re := regexp.MustCompile(f.Old)
				if n := len(re.FindAllStringIndex(body, -1)); n != 1 {
					return nil, fmt.Errorf("tabgen: %s: fix %q matches %d times", name, f.Old, n)
				}
				body = re.ReplaceAllString(body, f.New)
			}
			root, err := parse(body)
			if err != nil {
				return nil, fmt.Errorf("tabgen: %s: %w", name, err)
			}
			return shape(name, root)
		}
	}
	return nil, fmt.Errorf("tabgen: table %s unterminated", name)
}

// balanced reports whether body opened at least one brace and closed all.
func balanced(body string) (closed, ok bool) {
	depth, opened := 0, false
	for _, c := range body {
		switch c {
		case '{':
			depth++
			opened = true
		case '}':
			depth--
		}
	}
	return opened && depth == 0, true
}

func parse(body string) (*node, error) {
	i := strings.Index(body, "{")
	if i < 0 {
		return nil, fmt.Errorf("no body")
	}
	n, _, err := parseNode(body, i+1)
	return n, err
}

func parseNode(s string, i int) (*node, int, error) {
	n := &node{}
	var err error
	var cur strings.Builder
	flush := func() {
		t := strings.TrimSpace(cur.String())
		cur.Reset()
		if twoWords.MatchString(t) {
			err = fmt.Errorf("two elements without a comma: %q", t)
		}
		if t != "" {
			n.leaf = append(n.leaf, strings.Join(strings.Fields(t), " "))
		}
	}
	for i < len(s) {
		switch c := s[i]; c {
		case '{':
			ch, j, err := parseNode(s, i+1)
			if err != nil {
				return nil, 0, err
			}
			if err != nil {
				return nil, 0, err
			}
			n.children = append(n.children, ch)
			i = j
			continue
		case '}':
			flush()
			return n, i + 1, err
		case ',':
			flush()
		default:
			cur.WriteByte(c)
		}
		i++
	}
	return nil, 0, fmt.Errorf("unbalanced braces")
}

func shape(name string, root *node) (*Table, error) {
	t := &Table{Name: name}
	var walk func(n *node, depth int) error
	walk = func(n *node, depth int) error {
		if len(n.children) > 0 && len(n.leaf) > 0 {
			return fmt.Errorf("%s: mixed brace and scalar elements", name)
		}
		count := len(n.leaf)
		if len(n.children) > 0 {
			count = len(n.children)
		}
		if depth == len(t.Dims) {
			t.Dims = append(t.Dims, count)
		} else if t.Dims[depth] != count {
			return fmt.Errorf("%s: ragged table at depth %d (%d vs %d)", name, depth, t.Dims[depth], count)
		}
		if len(n.children) == 0 {
			t.Elems = append(t.Elems, n.leaf...)
			return nil
		}
		for _, c := range n.children {
			if err := walk(c, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root, 0); err != nil {
		return nil, err
	}
	return t, nil
}

// GoName converts Default_Tx_8x8_Cdf to DefaultTx8x8Cdf.
func GoName(name string) string {
	return strings.ReplaceAll(name, "_", "")
}

// Emit writes the Go declaration of t with element type elem.
func Emit(t *Table, elem string) string {
	var sb strings.Builder
	typ := ""
	for _, d := range t.Dims {
		typ += fmt.Sprintf("[%d]", d)
	}
	typ += elem
	fmt.Fprintf(&sb, "// %s is %s from the specification.\nvar %s = %s", GoName(t.Name), t.Name, GoName(t.Name), typ)
	idx := 0
	var rec func(depth int)
	rec = func(depth int) {
		sb.WriteString("{")
		n := t.Dims[depth]
		for k := 0; k < n; k++ {
			if depth == len(t.Dims)-1 {
				sb.WriteString(t.Elems[idx])
				idx++
				if k < n-1 {
					sb.WriteString(", ")
				}
			} else {
				sb.WriteString("\n")
				rec(depth + 1)
				sb.WriteString(",")
			}
		}
		if depth != len(t.Dims)-1 {
			sb.WriteString("\n")
		}
		sb.WriteString("}")
	}
	rec(0)
	sb.WriteString("\n\n")
	return sb.String()
}
