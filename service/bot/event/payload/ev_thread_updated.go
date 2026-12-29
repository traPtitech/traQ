package payload

import "time"

// ThreadUpdated THREAD_UPDATEDイベントペイロード
type ThreadUpdated struct {
	Base
	Thread Thread `json:"thread"`
}

func MakeThreadUpdated(et time.Time, thread Thread) *ThreadUpdated {
	return &ThreadUpdated{
		Base:   MakeBase(et),
		Thread: thread,
	}
}
