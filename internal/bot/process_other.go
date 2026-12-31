//go:build !linux

package bot

import "time"

func processCPU() (time.Duration, bool) { return 0, false }
func processRSS() (uint64, bool)        { return 0, false }
