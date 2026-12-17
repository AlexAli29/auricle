package daemon

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/AlexAli29/auricle/internal/audio"
	"github.com/AlexAli29/auricle/internal/ipc"
)

func (d *Daemon) connectedAudioDevice(address string) *ipc.Error {
	d.mu.Lock()
	defer d.mu.Unlock()
	rt := d.devices[strings.ToUpper(address)]
	if rt == nil || !rt.bt.Paired {
		return &ipc.Error{Code: ipc.CodeDeviceNotFound, Message: "paired device required"}
	}
	if !rt.bt.Connected {
		return &ipc.Error{Code: ipc.CodeDeviceNotConnected, Message: "connect the device first"}
	}
	return nil
}

func (d *Daemon) registerAudioControls(s *ipc.Server) {
	var updates sync.Mutex
	for _, method := range []string{"get_audio_controls", "set_audio_codec", "set_balance"} {
		s.Handle(method, func(ctx context.Context, params json.RawMessage) (any, *ipc.Error) {
			var p struct {
				Address string `json:"address"`
				Balance *int   `json:"balance"`
				Codec   string `json:"codec"`
			}
			if json.Unmarshal(params, &p) != nil || p.Address == "" ||
				(method == "set_audio_codec") != (p.Codec != "") || (method == "set_balance") != (p.Balance != nil) ||
				p.Balance != nil && (*p.Balance < -100 || *p.Balance > 100) {
				return nil, &ipc.Error{Code: ipc.CodeBadRequest, Message: "invalid parameters for " + method}
			}
			updates.Lock()
			defer updates.Unlock()
			if ierr := d.connectedAudioDevice(p.Address); ierr != nil {
				return nil, ierr
			}
			ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			result, err := audio.AudioControls(ctx, p.Address, p.Codec, p.Balance)
			if err != nil {
				return nil, &ipc.Error{Code: ipc.CodeNotSupported, Message: err.Error()}
			}
			if p.Codec != "" {
				go d.refreshAudioProfile(d.rootCtx, strings.ToUpper(p.Address))
			}
			return result, nil
		})
	}
}
