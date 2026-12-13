package mobilebridge

import (
	"context"
	"errors"

	"github.com/egoist/mygo"
)

// OWNER: track platform. Frozen signature: IsTV(ctx) (bool, error).

type isTVReply struct {
	TV bool `json:"tv"`
}

// IsTV asks the native side whether this device is a television (Android
// UiModeManager reports UI_MODE_TYPE_TELEVISION, or the leanback feature is
// present). It returns false, nil where the native plugin is unavailable
// (desktop, iOS, tests).
func IsTV(ctx context.Context) (bool, error) {
	return isTVWith(ctx, mygoNativeAdapter{p: mygo.Native(PluginID)})
}

func isTVWith(ctx context.Context, native nativeTransport) (bool, error) {
	if native == nil || !native.Available() {
		return false, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var resp isTVReply
	if err := native.Call(ctx, "isTV", nil, &resp); err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return false, nil
		}
		return false, err
	}
	return resp.TV, nil
}
