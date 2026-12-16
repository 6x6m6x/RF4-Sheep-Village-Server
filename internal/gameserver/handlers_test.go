package gameserver

import (
	"reflect"
	"testing"

	"rf4server/internal/proto"
)

func TestFeatureHandlerRegistrations(t *testing.T) {
	d := NewDispatch(nil)
	registerHandlers(d)

	for _, tc := range []struct {
		main, sub uint8
		want      Handler
	}{
		{3, 7, hCheckTicket},
		{9, 1, hCraft},
		{9, 3, hCraftMine2},
		{9, 4, hCraftCost},
		{9, 6, hCraftAddTemplate},
		{9, 7, hCraftDeleteTemplate},
		{20, 1, hMarketRate},
		{20, 2, hMarketSell},
		{20, 3, hMarketLots},
		{20, 4, hMarketSellOffer},
		{21, 1, hWorkshopList},
		{21, 2, hWorkshopDiag},
		{21, 3, hWorkshopPreview},
		{21, 4, hWorkshopOrder},
		{17, 12, hRodSetDepth},
		{17, 13, hRodSetClip},
		{17, 14, hRodSetDrag},
		{17, 15, hRodSetSpeed},
		{4, 9, hItemSetFlag},
		{4, 10, hItemSetSlot},
		{3, 20, hChangeName},
		{3, 21, hChangeRegion},
		{3, 23, hVerifyEmail},
		{21, 5, hWorkshopRedeem},
		{22, 5, hStoreBoats},
		{18, 1, hRodPodSetSlot},
		{18, 2, hRodPodSetMaster},
		{5, 2, hSkillLearn},
		{5, 3, hSkillReset},
		{5, 4, hSkillResetAll},
	} {
		got := d.exact[key2{tc.main, tc.sub}]
		if got == nil || reflect.ValueOf(got).Pointer() != reflect.ValueOf(tc.want).Pointer() {
			t.Errorf("%d/%d handler = %p, want %p", tc.main, tc.sub, got, tc.want)
		}
	}

	for key, want := range map[key2]ResponseContractRule{
		{21, 5}: {Kind: proto.KindArgs, ArgCode: "145"}, // 我方定稿：21/5 工坊兑换返空 args(145)，无物品白名单
		{22, 5}: {Kind: proto.KindArgs, ArgCode: "149", ArgItemTypeIDs: []uint32{560}},
	} {
		if got := d.responses[key]; !reflect.DeepEqual(got, want) {
			t.Errorf("%d/%d response = %+v, want %+v", key.main, key.sub, got, want)
		}
	}
}
