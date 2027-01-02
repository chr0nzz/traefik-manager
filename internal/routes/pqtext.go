package routes

import "strings"

func HTTPRouterNames(f *Parsed) []string {
	return sectionOf(f.Display, "http", "routers").keys()
}

func PQOnlyText(names []string) string {
	var b strings.Builder
	b.WriteString("tls:\n  options:\n    default:\n      minVersion: " + strictVersion + "\n      curvePreferences:\n")
	for _, n := range names {
		b.WriteString("        - " + n + "\n")
	}
	return b.String()
}

type DiffLine struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

func LineDiff(before, after string, most int) []DiffLine {
	a, b := strings.Split(strings.TrimSuffix(before, "\n"), "\n"), strings.Split(strings.TrimSuffix(after, "\n"), "\n")
	if before == "" {
		a = nil
	}
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	end := 0
	for end < len(a)-start && end < len(b)-start && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	x, y := a[start:len(a)-end], b[start:len(b)-end]
	var middle []DiffLine
	if len(x)*len(y) <= 4_000_000 {
		middle = commonDiff(x, y)
	} else {
		for _, l := range x {
			middle = append(middle, DiffLine{"-", l})
		}
		for _, l := range y {
			middle = append(middle, DiffLine{"+", l})
		}
	}
	full := []DiffLine{}
	for _, l := range a[:start] {
		full = append(full, DiffLine{" ", l})
	}
	full = append(full, middle...)
	for _, l := range a[len(a)-end:] {
		full = append(full, DiffLine{" ", l})
	}
	return around(full, most)
}

func commonDiff(x, y []string) []DiffLine {
	width := len(y) + 1
	best := make([]int32, (len(x)+1)*width)
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				best[i*width+j] = best[(i+1)*width+j+1] + 1
			} else {
				best[i*width+j] = max(best[(i+1)*width+j], best[i*width+j+1])
			}
		}
	}
	var out []DiffLine
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			out = append(out, DiffLine{" ", x[i]})
			i, j = i+1, j+1
		case j == len(y) || i < len(x) && best[(i+1)*width+j] >= best[i*width+j+1]:
			out = append(out, DiffLine{"-", x[i]})
			i++
		default:
			out = append(out, DiffLine{"+", y[j]})
			j++
		}
	}
	return out
}

func depthOf(line string) int {
	trimmed := strings.TrimLeft(line, " ")
	if trimmed == "" || trimmed[0] == '#' {
		return -1
	}
	return len(line) - len(trimmed)
}

func around(all []DiffLine, most int) []DiffLine {
	show := make([]bool, len(all))
	for i, l := range all {
		if l.Kind == " " {
			continue
		}
		show[i] = true
		depth := depthOf(l.Text)
		for j := i - 1; j >= 0 && depth > 0; j-- {
			if d := depthOf(all[j].Text); d >= 0 && d < depth {
				show[j], depth = true, d
			}
		}
	}
	out, gap := []DiffLine{}, false
	for i, l := range all {
		switch {
		case !show[i]:
			gap = true
			continue
		case gap && len(out) > 0:
			out = append(out, DiffLine{"gap", ""})
		}
		gap = false
		if len(out) >= most {
			return append(out, DiffLine{"gap", ""})
		}
		out = append(out, l)
	}
	return out
}
