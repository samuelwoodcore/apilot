package cli

import "fmt"

func runProgressStage(project string, step, total int, title string, action func() error) error {
	if action == nil {
		return fmt.Errorf("progress action is nil")
	}
	return action()
}
