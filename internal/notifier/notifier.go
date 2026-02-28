package notifier

import (
	"fmt"
	"io"
	"strings"

	"github.com/fatih/color"

	"apilot/internal/types"
)

type Notifier struct {
	out    io.Writer
	prefix string
}

func New(out io.Writer) *Notifier {
	color.NoColor = true
	return &Notifier{out: out}
}

func (n *Notifier) SetPrefix(prefix string) {
	n.prefix = strings.TrimSpace(prefix)
}

func (n *Notifier) PrintChangeSet(cs types.ChangeSet) {
	headerText := "⚡ apilot detected changes in " + cs.FilePath
	if n.prefix != "" {
		headerText = n.prefix + " - " + headerText
	}
	header := color.New(color.FgCyan, color.Bold).Sprint(headerText)
	fmt.Fprintln(n.out, header)
	fmt.Fprintln(n.out)

	for _, r := range cs.Added {
		line := fmt.Sprintf("✅ ADDED    %-6s %s", strings.ToUpper(r.Method), r.Path)
		fmt.Fprintln(n.out, color.New(color.FgGreen).Sprint(line))
	}
	for _, mr := range cs.Modified {
		line := fmt.Sprintf("✏️  MODIFIED %-6s %s", strings.ToUpper(mr.After.Method), mr.After.Path)
		fmt.Fprintln(n.out, color.New(color.FgYellow).Sprint(line))
		for _, d := range mr.Diff {
			fmt.Fprintln(n.out, "     → "+d)
		}
	}
	for _, r := range cs.Deleted {
		line := fmt.Sprintf("🗑️  DELETED  %-6s %s", strings.ToUpper(r.Method), r.Path)
		fmt.Fprintln(n.out, color.New(color.FgRed).Sprint(line))
	}

	fmt.Fprintln(n.out)
	if cs.IsBreaking {
		msg := fmt.Sprintf("⚠️  BREAKING CHANGE: %s", cs.Reason)
		fmt.Fprintln(n.out, color.New(color.FgRed, color.Bold).Sprint(msg))
	} else if hasAnyChange(cs) {
		fmt.Fprintln(n.out, color.New(color.FgGreen).Sprint("✓ Non-breaking change"))
	}
}

func (n *Notifier) PrintSyncResults(postmanErr, graphErr error) {
	if postmanErr != nil {
		fmt.Fprintln(n.out, color.New(color.FgRed).Sprintf("%s✗ Postman update failed: %v", n.prefixed(), postmanErr))
	} else {
		fmt.Fprintln(n.out, color.New(color.FgGreen).Sprintf("%s✓ Postman collection updated", n.prefixed()))
	}

	if graphErr != nil {
		fmt.Fprintln(n.out, color.New(color.FgRed).Sprintf("%s✗ Neo4j write failed: %v", n.prefixed(), graphErr))
	} else {
		fmt.Fprintln(n.out, color.New(color.FgGreen).Sprintf("%s✓ Change saved to graph (Neo4j)", n.prefixed()))
	}
	fmt.Fprintln(n.out)
}

func (n *Notifier) PrintHistory(history []types.ChangeSet) {
	const (
		timeW   = 19
		projW   = 16
		fileW   = 44
		statusW = 14
		reasonW = 64
	)
	sep := "+" + strings.Repeat("-", timeW+2) +
		"+" + strings.Repeat("-", projW+2) +
		"+" + strings.Repeat("-", fileW+2) +
		"+" + strings.Repeat("-", statusW+2) +
		"+" + strings.Repeat("-", reasonW+2) + "+"

	fmt.Fprintln(n.out, sep)
	fmt.Fprintf(
		n.out,
		"| %s | %s | %s | %s | %s |\n",
		padOrTrim("Time (UTC)", timeW),
		padOrTrim("Project", projW),
		padOrTrim("File", fileW),
		padOrTrim("Status", statusW),
		padOrTrim("Reason", reasonW),
	)
	fmt.Fprintln(n.out, sep)

	for _, cs := range history {
		breakingLabel := "NON-BREAKING"
		c := color.New(color.FgGreen)
		if cs.IsBreaking {
			breakingLabel = "BREAKING"
			c = color.New(color.FgRed, color.Bold)
		}
		reason := strings.TrimSpace(cs.Reason)
		if reason == "" {
			reason = "-"
		}
		project := strings.TrimSpace(cs.ProjectName)
		if project == "" || project == "<nil>" {
			project = "-"
		}

		fmt.Fprintf(
			n.out,
			"| %s | %s | %s | %s | %s |\n",
			padOrTrim(cs.Timestamp.UTC().Format("2006-01-02 15:04:05"), timeW),
			padOrTrim(project, projW),
			padOrTrim(cs.FilePath, fileW),
			padOrTrim(c.Sprint(breakingLabel), statusW),
			padOrTrim(reason, reasonW),
		)
	}
	fmt.Fprintln(n.out, sep)
}

func hasAnyChange(cs types.ChangeSet) bool {
	return len(cs.Added) > 0 || len(cs.Modified) > 0 || len(cs.Deleted) > 0
}

func (n *Notifier) prefixed() string {
	if n.prefix == "" {
		return ""
	}
	return n.prefix + " - "
}

func padOrTrim(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if len(s) > width {
		if width <= 3 {
			return s[:width]
		}
		return s[:width-3] + "..."
	}
	if len(s) < width {
		return s + strings.Repeat(" ", width-len(s))
	}
	return s
}
