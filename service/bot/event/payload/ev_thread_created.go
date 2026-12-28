package payload

import "time"

// ThreadCreated THREAD_CREATEDイベントペイロード
type ThreadCreated struct {
	Base
	Thread Thread `json:"thread"`
}

func MakeThreadCreated(et time.Time, thread Thread) *ThreadCreated {
	return &ThreadCreated{
		Base:   MakeBase(et),
		Thread: thread,
	}
}
