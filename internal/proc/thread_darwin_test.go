package proc_test

// firstThreadExits is for Linux, where a test uses it.
func firstThreadExits(string) { panic("no thread exits by itself here") }
