package bot

import (
	"fmt"
	"os"
	"syscall"
	"time"
)

func processCPU() (time.Duration, bool) {
	var r syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
		return 0, false
	}
	return time.Duration(r.Utime.Nano() + r.Stime.Nano()), true
}

func processRSS() (uint64, bool) {
	f, err := os.Open("/proc/self/statm")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	var total, rss uint64
	_, err = fmt.Fscan(f, &total, &rss)
	return rss * uint64(os.Getpagesize()), err == nil
}
