package payload

import "time"

// ThreadLeft THREAD_LEFTイベントペイロード
type ThreadLeft struct {
	Base
	Thread Thread `json:"thread"`
}

func MakeThreadLeft(et time.Time, thread Thread) *ThreadLeft {
	return &ThreadLeft{
		Base:   MakeBase(et),
		Thread: thread,
	}
}
