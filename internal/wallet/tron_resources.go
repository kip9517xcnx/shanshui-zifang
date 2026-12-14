package wallet

import (
	"context"
	"errors"
)

// Energy and both bandwidth values are remaining units for this address.
// Bandwidth from stake (including delegation) and the free quota settle separately.
type TronResources struct {
	Energy, EnergyLimit, StakedBandwidth, FreeBandwidth, At int64
	StakedBandwidthLimit, FreeBandwidthLimit                int64 `json:",omitempty"`
}

type TronEstimate struct {
	Resources TronResources
	Energy    int64
	ShortTRX  bool `json:",omitempty"`
}

func (c node) tronResources(ctx context.Context, owner string) (TronResources, error) {
	var r struct{ EnergyLimit, EnergyUsed, NetLimit, NetUsed, FreeNetLimit, FreeNetUsed int64 }
	if err := c.post(ctx, "/wallet/getaccountresource", map[string]any{"address": owner, "visible": true}, &r); err != nil {
		return TronResources{}, err
	}
	if min(r.EnergyLimit, r.EnergyUsed, r.NetLimit, r.NetUsed, r.FreeNetLimit, r.FreeNetUsed) < 0 {
		return TronResources{}, errors.New("节点返回了无效的波场资源数量")
	}
	return TronResources{
		Energy: max(0, r.EnergyLimit-r.EnergyUsed), EnergyLimit: r.EnergyLimit,
		StakedBandwidth: max(0, r.NetLimit-r.NetUsed), StakedBandwidthLimit: r.NetLimit,
		FreeBandwidth: max(0, r.FreeNetLimit-r.FreeNetUsed), FreeBandwidthLimit: r.FreeNetLimit, At: nowMS(),
	}, nil
}
