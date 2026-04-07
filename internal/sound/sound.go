// Package sound provides a best-effort audio hook after session events.
// It spawns paplay as a subprocess and does not block the caller.
package sound

import (
	"log"
	"os/exec"
)

// Play spawns paplay to play the audio file at path.
// It is non-blocking: the subprocess runs in the background.
// Any error is logged and silently dropped — audio failure must not affect timer state.
func Play(path string) {
	if path == "" {
		return
	}

	cmd := exec.Command("paplay", path)
	if err := cmd.Start(); err != nil {
		log.Printf("[sound] paplay start failed: %v", err)
		return
	}

	// Wait in a goroutine to reap the child process and log errors.
	go func() {
		if err := cmd.Wait(); err != nil {
			log.Printf("[sound] paplay exited: %v", err)
		}
	}()
}
