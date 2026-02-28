package types

import "time"

type Route struct {
	Method      string  `json:"method"`
	Path        string  `json:"path"`
	Params      []Param `json:"params,omitempty"`
	Body        []Field `json:"body,omitempty"`
	Response    []Field `json:"response,omitempty"`
	Auth        string  `json:"auth,omitempty"`
	Description string  `json:"description,omitempty"`
	SourceFile  string  `json:"sourceFile,omitempty"`
	LineNumber  int     `json:"lineNumber,omitempty"`
}

type Param struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	In       string `json:"in"` // "query", "path", "header"
}

type Field struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Example  any    `json:"example,omitempty"`
}

type ChangeSet struct {
	Timestamp   time.Time       `json:"timestamp"`
	ProjectName string          `json:"projectName,omitempty"`
	FilePath    string          `json:"filePath"`
	GitCommit   string          `json:"gitCommit,omitempty"`
	Hostname    string          `json:"hostname,omitempty"`
	Added       []Route         `json:"added,omitempty"`
	Modified    []ModifiedRoute `json:"modified,omitempty"`
	Deleted     []Route         `json:"deleted,omitempty"`
	IsBreaking  bool            `json:"isBreaking"`
	Reason      string          `json:"reason,omitempty"`
}

type ModifiedRoute struct {
	Before Route    `json:"before"`
	After  Route    `json:"after"`
	Diff   []string `json:"diff,omitempty"` // human-readable changes
}
