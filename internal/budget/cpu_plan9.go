package budget

import "time"

func CPU() time.Duration { return -1 } // TODO: /proc/$pid/status times
