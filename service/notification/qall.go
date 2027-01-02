package notification

import (
	"github.com/leandro-lugaresi/hub"

	"github.com/traPtitech/traQ/event"
	"github.com/traPtitech/traQ/service/qall"
	"github.com/traPtitech/traQ/service/ws"
)

// startQallRoomStateNotifications は全ルームの状態を、変更された順に1つずつ送る。並行に送ると、古い状態が後から届くことがある
func (ns *Service) startQallRoomStateNotifications() {
	sub := ns.hub.Subscribe(notificationBufferSize, event.QallRoomStateChanged)
	go func() {
		for msg := range sub.Receiver {
			qallRoomStateChangedHandler(ns, msg)
		}
	}()
}

func qallRoomStateChangedHandler(ns *Service, ev hub.Message) {
	ns.messageWriter.WriteMessage(
		"QALL_ROOM_STATE_CHANGED",
		map[string]any{
			"roomStates": ev.Fields["roomStates"].([]qall.RoomWithParticipants),
		},
		ws.TargetAll(),
	)
}
