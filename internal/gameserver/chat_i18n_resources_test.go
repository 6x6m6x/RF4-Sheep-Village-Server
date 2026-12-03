package gameserver

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Fixed reward consumers must have real translations, not merely an ID fallback.
// Dynamic event/loot-box rewards may use any catalog item and retain fallback names.
func TestChatItemCoverageByConsumer(t *testing.T) {
	groups := map[string][]string{}
	for level := int64(2); level <= 11; level++ {
		for _, skill := range []int64{1, 2} {
			gifts, ok := levelGiftFor(level, skill)
			if !ok || len(gifts) == 0 {
				t.Fatalf("missing gift definition for level %d, skill %d", level, skill)
			}
			for _, gift := range gifts {
				groups["level gifts"] = append(groups["level gifts"], gift.ItemID)
			}
		}
	}
	for _, cup := range qualificationCupByBranch {
		groups["qualification/event cups"] = append(groups["qualification/event cups"], cup.ItemID)
	}
	groups["qualification/event cups"] = append(groups["qualification/event cups"], qualificationTotalCup.ItemID)
	for _, milestones := range [][]rarityMilestone{rareSpeciesMilestones, superRareSpeciesMilestones} {
		for _, milestone := range milestones {
			groups["rarity milestones"] = append(groups["rarity milestones"], milestone.ItemID)
		}
	}
	// Catalog-driven waterbody trophies and collection statuettes are checked
	// against the read-only database by i18n.TestEntityResourcesMatchStaticCatalog.
	for _, language := range []string{"zh", "en", "ru"} {
		data, err := os.ReadFile("../i18n/locales/items." + language + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var names map[string]string
		if err := json.Unmarshal(data, &names); err != nil {
			t.Fatal(err)
		}
		for consumer, ids := range groups {
			for _, id := range ids {
				if strings.TrimSpace(names[id]) == "" {
					t.Errorf("%s/%s: missing translation for %s", language, consumer, id)
				}
			}
		}
	}
}

func TestLocalizedRewardPunctuation(t *testing.T) {
	for language, want := range map[string]string{
		"zh": "获得奖赏：「Cup A」「Cup B」",
		"en": "Rewards received: “Cup A”“Cup B”",
		"ru": "Получены награды: «Cup A»«Cup B»",
	} {
		if got := qualificationCupsBroadcastText([]string{"Cup A", "Cup B"}, language); got != want {
			t.Errorf("%s: got %q, want %q", language, got, want)
		}
	}
}

func TestLocalizedChatResourcesExcludeChinesePunctuation(t *testing.T) {
	for _, language := range []string{"en", "ru"} {
		for id, text := range chatCatalog[language] {
			if strings.ContainsAny(text, "【】「」、") {
				t.Errorf("Chinese punctuation in %s/%s: %q", language, id, text)
			}
		}
	}
}

func TestLevelGiftListUsesLocalizedSeparator(t *testing.T) {
	for _, language := range []string{"en", "ru"} {
		srv, _ := newStaticRigTestServer(t)
		setChatTestLanguage(t, srv, language)
		sess, peer := newTunnelProbe(t, srv)
		srv.sessions[sess.ID] = sess
		ch := collectHookedChat(peer)
		srv.notifyLevelUpGiftChat(sess.Userid, 11, 2)
		texts := finishHookedChat(t, sess, ch)
		if len(texts) != 1 || !strings.Contains(texts[0], "×1, ") || strings.ContainsAny(texts[0], "、") {
			t.Fatalf("%s multi-item gift punctuation: %q", language, texts)
		}
	}
}
