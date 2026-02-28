package cli

import (
	"fmt"
	"strings"
	"time"
)

var progressFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func runProgressStage(project string, step, total int, title string, action func() error) error {
	label := fmt.Sprintf("%s - [%d/%d] %s", project, step, total, title)
	start := time.Now()
	done := make(chan error, 1)

	go func() {
		done <- action()
	}()

	ticker := time.NewTicker(120 * time.Millisecond)
	defer ticker.Stop()

	frameIdx := 0
	progress := 0
	forward := true
	for {
		select {
		case err := <-done:
			elapsed := time.Since(start).Round(10 * time.Millisecond)
			finalBar := renderProgressBar(100, 24)
			if err != nil {
				fmt.Printf("\r✗ %s %s 100%% (%s)\n", finalBar, label, elapsed)
				return err
			}
			fmt.Printf("\r✓ %s %s 100%% (%s)\n", finalBar, label, elapsed)
			return nil
		case <-ticker.C:
			frame := progressFrames[frameIdx%len(progressFrames)]
			frameIdx++
			if forward {
				progress += 4
				if progress >= 90 {
					progress = 90
					forward = false
				}
			} else {
				progress -= 2
				if progress <= 55 {
					progress = 55
					forward = true
				}
			}
			bar := renderProgressBar(progress, 24)
			fmt.Printf("\r%s %s %s %3d%%", frame, bar, label, progress)
		}
	}
}

func renderProgressBar(percent int, width int) string {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	filled := (percent * width) / 100
	if filled > width {
		filled = width
	}
	empty := width - filled
	return fmt.Sprintf("[%s%s]", strings.Repeat("█", filled), strings.Repeat("░", empty))
}
