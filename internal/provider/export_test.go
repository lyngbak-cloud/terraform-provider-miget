package provider

import "time"

func SetProjectDeleteWait(d time.Duration) func() {
	old := projectDeleteWait
	projectDeleteWait = d
	return func() { projectDeleteWait = old }
}
