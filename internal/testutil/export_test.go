package testutil

// The tests are in package testutil_test, so that their TestMain calls
// testutil.Main as every other package's does.
var (
	Holding        = holding
	RetryWhileBusy = retryWhileBusy
	Differences    = differences
	// UncheckedLiveCommand is LiveCommand without its check for the live tag,
	// so that make check can test the rest of it on a fake program.
	UncheckedLiveCommand = liveCommand
)

func Snapshot(path string) map[string]string {
	return snapshot([]watched{{
		path: path,
	}})
}

const (
	LiveBuild           = liveBuild
	ScriptRetryInterval = scriptRetryInterval
	ScriptRetryLimit    = scriptRetryLimit
	WaitLimit           = waitLimit
)
