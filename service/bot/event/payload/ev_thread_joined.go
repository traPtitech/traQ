package payload

import "time"

// ThreadJoined THREAD_JOINEDイベントペイロード
type ThreadJoined struct {
	Base
	Thread Thread `json:"thread"`
}

func MakeThreadJoined(et time.Time, thread Thread) *ThreadJoined {
	return &ThreadJoined{
		Base:   MakeBase(et),
		Thread: thread,
	}
}
