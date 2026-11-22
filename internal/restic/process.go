package restic

import "time"

// cancelWaitDelay is how long Wait waits for I/O after the context is
// cancelled and the process group is killed.
const cancelWaitDelay = 3 * time.Second
