package gameserver

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"rf4server/internal/i18n"
	"rf4server/internal/proto"
)

func setChatTestLanguage(t *testing.T, s *Server, language string) {
	t.Helper()
	s.cfg.Region = strings.ToUpper(language)
	if got := s.chatLanguage(); got != language {
		t.Fatalf("catalog language %q has no matching region: got %q", language, got)
	}
}

func assertChatContains(t *testing.T, text string, fragments ...string) {
	t.Helper()
	if text == "" || strings.Contains(text, "%!") {
		t.Fatalf("invalid chat text: %q", text)
	}
	for _, fragment := range fragments {
		if fragment == "" || !strings.Contains(text, fragment) {
			t.Errorf("chat %q does not contain %q", text, fragment)
		}
	}
}

func TestLocalizedGearMenusAndReports(t *testing.T) {
	for language, messages := range chatCatalog {
		t.Run(language, func(t *testing.T) {
			assertChatContains(t, gearAssistantHelp(language), messages[msgGearOverloadMenu], messages[msgGearStaminaMenu], messages[msgGearDrinkMenu])
			for name, feature := range gearFeatures {
				label := messages[feature.label]
				for _, tc := range []struct {
					action        string
					enabled, next bool
					body          string
				}{
					{"", false, false, messages[msgGearStatusLabel] + messages[msgGearStatusOff]},
					{"", true, true, messages[msgGearStatusLabel] + messages[msgGearStatusOn]},
					{"on", false, true, label + messages[feature.onNew]},
					{"on", true, true, label + messages[msgGearAlreadyOn]},
					{"off", true, false, label + messages[feature.offNew]},
					{"off", false, false, label + messages[msgGearAlreadyOff]},
					{"desc", false, false, messages[feature.desc]},
					{"desc", true, true, messages[feature.desc]},
				} {
					next, reply := gearReply(feature, tc.action, tc.enabled, language)
					want := tc.body + "\n" + gearSep + "\n" + messages[msgGearFooter]
					if next != tc.next || reply != want {
						t.Errorf("%s/%s/%t: got (%t, %q), want (%t, %q)", name, tc.action, tc.enabled, next, reply, tc.next, want)
					}
				}
			}
			want := fmt.Sprintf(messages[msgDrinkReport], 2, 1, 1)
			if got := drinkReportText(2, 61*time.Second, language); got != want {
				t.Errorf("drink report = %q, want %q", got, want)
			}
			if drinkReportText(0, 0, language) != "" {
				t.Fatal("empty drink report must stay silent")
			}
		})
	}
}

func TestLocalizedGearAssistantPersistsSettings(t *testing.T) {
	for language, messages := range chatCatalog {
		t.Run(language, func(t *testing.T) {
			env := newDLineTestEnv(t, 1000001)
			setChatTestLanguage(t, env.srv, language)
			if _, err := env.db.EnsureProfile(t.Context(), env.sess.Userid); err != nil {
				t.Fatal(err)
			}
			card := decodeWrappedBytes(t, env.invoke(t, 24, 19, proto.Args524(proto.U32(uint32(gearAssistantUID)))))
			if card.TypeID != 2002 || card.Fields[1].StrOr() != messages[msgGearAssistantName] {
				t.Fatalf("unlocalized contact: %+v", card)
			}
			enable := "overload on"
			commands := []string{"help", "off", "back", "menu"}
			if language == "ru" {
				enable = "защита включить"
				commands = []string{"описание", "выключить", "назад", "меню"}
			}
			sendGearAssistantForTest(t, env.srv, env.sess, enable)
			on, err := readOverloadProtection(t.Context(), env.db.SQL, env.sess.Userid)
			if err != nil || !on {
				t.Fatalf("command did not enable protection: %v", err)
			}
			for _, command := range commands {
				sendGearAssistantForTest(t, env.srv, env.sess, command)
			}
			on, err = readOverloadProtection(t.Context(), env.db.SQL, env.sess.Userid)
			if err != nil || on {
				t.Fatalf("command did not disable protection: %v", err)
			}
			mails, err := env.db.MailList(t.Context(), env.sess.Userid, false)
			if err != nil {
				t.Fatal(err)
			}
			feature := gearFeatures["overload"]
			_, enabledReply := gearReply(feature, "on", false, language)
			_, statusReply := gearReply(feature, "", true, language)
			helpReply := messages[feature.desc] + "\n\n" + statusReply
			_, disabledReply := gearReply(feature, "off", true, language)
			want := map[string]int{}
			for _, reply := range []string{enabledReply, helpReply, disabledReply, gearAssistantHelp(language), gearAssistantHelp(language)} {
				want[reply]++
			}
			for _, mail := range mails {
				if mail.Sender == gearAssistantUID {
					if want[mail.Text] <= 0 {
						t.Errorf("unexpected assistant reply: %q", mail.Text)
					}
					want[mail.Text]--
				}
			}
			for text, count := range want {
				if count != 0 {
					t.Errorf("reply %q: missing count %d", text, count)
				}
			}
		})
	}
}

func TestGearCommandLocalizedAliases(t *testing.T) {
	tests := []struct {
		input string
		want  gearCommand
	}{
		{"帮助", gearCommand{mode: "help"}},
		{"过载 开", gearCommand{mode: "cmd", feature: "overload", action: "on"}},
		{"耐力 关闭", gearCommand{mode: "cmd", feature: "stamina", action: "off"}},
		{"酒兴 状态", gearCommand{mode: "cmd", feature: "drink"}},
		{"помощь", gearCommand{mode: "help"}},
		{"меню", gearCommand{mode: "help"}},
		{"справка", gearCommand{mode: "help"}},
		{"защита включить", gearCommand{mode: "cmd", feature: "overload", action: "on"}},
		{"ПЕРЕГРУЗКА ВЫКЛ", gearCommand{mode: "cmd", feature: "overload", action: "off"}},
		{"выносливость", gearCommand{mode: "cmd", feature: "stamina"}},
		{"алкоголь", gearCommand{mode: "cmd", feature: "drink"}},
		{"1 да", gearCommand{mode: "cmd", feature: "overload", action: "on"}},
		{"2 нет", gearCommand{mode: "cmd", feature: "stamina", action: "off"}},
		{"3 статус", gearCommand{mode: "cmd", feature: "drink"}},
		{"защита описание", gearCommand{mode: "cmd", feature: "overload", action: "desc"}},
		{"алкоголь назад", gearCommand{mode: "cmd", feature: "drink", action: "back"}},
		{"вкл", gearCommand{mode: "cmd", feature: "overload", action: "on"}},
		{"выкл", gearCommand{mode: "cmd", feature: "overload", action: "off"}},
		{"статус", gearCommand{mode: "cmd", feature: "overload"}},
		{"описание", gearCommand{mode: "cmd", feature: "overload", action: "desc"}},
		{"назад", gearCommand{mode: "cmd", feature: "overload", action: "back"}},
		{"HELP", gearCommand{mode: "help"}},
		{"STAMINA ON", gearCommand{mode: "cmd", feature: "stamina", action: "on"}},
		{"  Защита\tВключить  ", gearCommand{mode: "cmd", feature: "overload", action: "on"}},
		{"", gearCommand{mode: "help"}},
		{"unknown", gearCommand{mode: "unknown"}},
		{"защита unknown", gearCommand{mode: "unknown"}},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			if got := parseGearCommand(tt.input); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestChatLanguageFollowsRegion(t *testing.T) {
	for region, want := range map[string]string{"RU": "ru", " ru ": "ru", "CN": "zh", "EN": "en", "US": "en", " us ": "en", "DE": "zh", "": "zh"} {
		s := &Server{}
		s.cfg.Region = region
		if got := s.chatLanguage(); got != want {
			t.Errorf("region %q: got %q, want %q", region, got, want)
		}
	}
	var absent *Server
	if absent.chatLanguage() != "zh" {
		t.Fatal("nil server must use source language")
	}
}

func TestRegionalChatPushAndPlayerText(t *testing.T) {
	for language, messages := range chatCatalog {
		t.Run(language, func(t *testing.T) {
			s, db := newRigTestServer(t)
			setChatTestLanguage(t, s, language)
			setWeatherTestTunable(t, s, "fish_hooked_chat", "1")
			sess, peer := newTunnelProbe(t, s)
			ch := collectHookedChat(peer)
			if _, err := db.SQL.Exec(`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh) VALUES('chat-localization-test','g_carp','草鱼')`); err != nil {
				t.Fatal(err)
			}
			fish := RolledFish{FishGUID: newFishGUID(), Species: "g_carp", WeightG: 3250, Grade: 2}
			if !s.notifyFishHooked(sess, fish, "chat-rod") {
				t.Fatal("hooked notification was not sent")
			}
			s.notifyFishReleased(sess, &fish)
			// Player text must pass through unchanged, even if it matches a dictionary key.
			const playerText = "钓具助手"
			if sess.Push(24, 27, buildChatEchoPush("", playerText, uint64(sess.Userid), 1)) == 0 {
				t.Fatal("player message was not sent")
			}
			texts := finishHookedChat(t, sess, ch)
			if len(texts) != 3 {
				t.Fatalf("unexpected messages: %q", texts)
			}
			fishName := i18n.FishName(language, "g_carp", "草鱼")
			rod := fmt.Sprintf(messages[msgRodLabel], shortGUID("chat-rod"))
			want := fmt.Sprintf(messages[msgFishHooked], rod, fishName, 3, 250)
			if texts[0] != want {
				t.Errorf("hooked notification = %q, want %q", texts[0], want)
			}
			want = fmt.Sprintf(messages[msgFishReleased], fishName, formatWeightG(3250))
			if texts[1] != want {
				t.Errorf("release notification = %q, want %q", texts[1], want)
			}
			if texts[2] != playerText {
				t.Fatalf("player text changed: %q", texts[2])
			}
		})
	}
}

func TestEscapeReasonTranslationsUseDomainIDs(t *testing.T) {
	reasons := map[string]i18n.MessageID{
		"脱钩离开": msgEscapeUnhooked, "断主线": msgEscapeMainLine,
		"断子线": msgEscapeLeader, "断竿": msgEscapeRod,
		"渔线轮超载": msgEscapeReel, "钓组组件断裂": msgEscapeComponent,
		"牙齿咬断钓组": msgEscapeTeeth,
		"泄力失效":   msgEscapeDragFailure, "泄力打滑": msgEscapeDragSlip, "剪线跑鱼": msgEscapeLineCut,
	}
	for language, messages := range chatCatalog {
		t.Run(language, func(t *testing.T) {
			s := &Server{}
			setChatTestLanguage(t, s, language)
			for reason, id := range reasons {
				if got := s.chatEscapeReason(reason); got != messages[id] {
					t.Errorf("%q: got %q, want %q", reason, got, messages[id])
				}
			}
			if got := s.chatEscapeReason("custom reason"); got != "custom reason" {
				t.Fatal(got)
			}
		})
	}
}

func TestLootBoxNamesPreserveExplicitNames(t *testing.T) {
	for language, messages := range chatCatalog {
		t.Run(language, func(t *testing.T) {
			s := &Server{}
			setChatTestLanguage(t, s, language)
			for _, tc := range []struct {
				box  lootBoxDef
				want string
			}{
				{defaultLootBoxDefs[0], messages[msgLootBoxName]},
				{lootBoxDef{ID: "custom"}, messages[msgLootBoxName]},
				{lootBoxDef{ID: "custom", Name: "  "}, messages[msgLootBoxName]},
				{lootBoxDef{ID: "event_box", Name: "福袋"}, "福袋"},
				{lootBoxDef{ID: "event_box", Name: "Custom reward"}, "Custom reward"},
				{lootBoxDef{ID: "custom", Name: "Custom box"}, "Custom box"},
			} {
				if got := s.lootBoxChatName(tc.box); got != tc.want {
					t.Errorf("%+v: got %q, want %q", tc.box, got, tc.want)
				}
			}
		})
	}
}

func TestQualificationCupNotificationsUseLocalizedNames(t *testing.T) {
	for language, messages := range chatCatalog {
		t.Run(language, func(t *testing.T) {
			srv, db := newStaticRigTestServer(t)
			setChatTestLanguage(t, srv, language)
			sess, peer := newTunnelProbe(t, srv)
			srv.sessions[sess.ID] = sess
			ch := collectHookedChat(peer)
			var tasks []int64
			for branch := int64(1); branch <= qualificationBranches; branch++ {
				tasks = append(tasks, qualificationBranchRuleIDs(branch, nil)...)
			}
			completeQualificationTasks(t, db, sess.Userid, tasks)
			cups := srv.ensureQualificationCups(t.Context(), sess.Userid)
			if len(cups) != qualificationBranches+1 {
				t.Fatalf("unexpected cups: %d", len(cups))
			}
			texts := finishHookedChat(t, sess, ch)
			if len(texts) != 1 {
				t.Fatalf("unexpected notifications: %q", texts)
			}
			assertChatContains(t, texts[0], messages[msgRewardReceived])
			for _, cup := range cups {
				assertChatContains(t, texts[0], i18n.ItemName(language, cup.ItemID, ""))
			}
			if again := srv.ensureQualificationCups(t.Context(), sess.Userid); len(again) != 0 {
				t.Fatal("cups granted twice")
			}
			if texts := finishHookedChat(t, sess, ch); len(texts) != 0 {
				t.Fatalf("duplicate notifications: %q", texts)
			}
		})
	}
}

func TestChatResourcesExcludeEntityNames(t *testing.T) {
	for language, messages := range chatCatalog {
		for id := range messages {
			if strings.HasPrefix(string(id), "fish.") || strings.HasPrefix(string(id), "item.") {
				t.Errorf("entity name in %s chat resource: %s", language, id)
			}
		}
	}
}

func TestLevelGiftChatUsesSharedItemNames(t *testing.T) {
	for language, want := range map[string]string{
		"zh": "升级礼物（2级）：毛翅目幼虫×30",
		"en": "Level 2 gift: Caddisfly larva×30",
		"ru": "Подарок за 2 уровень: Ручейник×30",
	} {
		t.Run(language, func(t *testing.T) {
			srv, _ := newStaticRigTestServer(t)
			setChatTestLanguage(t, srv, language)
			sess, peer := newTunnelProbe(t, srv)
			srv.sessions[sess.ID] = sess
			ch := collectHookedChat(peer)
			srv.notifyLevelUpGiftChat(sess.Userid, 2, 1)
			texts := finishHookedChat(t, sess, ch)
			if len(texts) != 1 || texts[0] != want {
				t.Fatalf("level gift notification = %q, want %q", texts, want)
			}
		})
	}
}

func TestLocalizedInteractionFailureEnvelopes(t *testing.T) {
	for _, language := range []string{"zh", "en", "ru"} {
		for _, operation := range []string{"keep", "release", "gear", "album"} {
			t.Run(language+"/"+operation, func(t *testing.T) {
				env := newDLineTestEnv(t, 1000001)
				setChatTestLanguage(t, env.srv, language)
				ctx := env.ctx(14, 5, proto.Args524(proto.Guid("11111111111111111111111111111111")))
				ctx.CallID = 42
				ctx.replyCapture = &ctxReplyCapture{}
				st := env.srv.stateFor(env.sess.Userid)
				st.Pending = &RolledFish{FishGUID: "22222222222222222222222222222222"}
				var want string
				errorType := "System.ArgumentException"
				switch operation {
				case "keep":
					env.srv.fishingKeep(ctx)
					want = map[string]string{
						"zh": "入护的鱼与本次钓获不一致",
						"en": "The fish to keep does not match the current catch",
						"ru": "Рыба для помещения в садок не соответствует текущему улову",
					}[language]
				case "release":
					env.srv.fishingRelease(ctx)
					want = map[string]string{
						"zh": "放生的鱼与本次钓获不一致",
						"en": "The fish to release does not match the current catch",
						"ru": "Рыба для отпускания не соответствует текущему улову",
					}[language]
				case "gear":
					st.Pending = nil
					ctx.Tree = proto.Args524(proto.Guid(zeroGUID), proto.Guid(zeroGUID))
					hDynamicRodBreak(ctx)
					errorType = "System.InvalidOperationException"
					want = map[string]string{
						"zh": "断件处理失败，请重新取竿后重试",
						"en": "Could not process broken gear. Re-equip the rod and try again",
						"ru": "Не удалось обработать поломку. Возьмите удилище заново и повторите попытку",
					}[language]
				case "album":
					if err := env.db.Close(); err != nil {
						t.Fatal(err)
					}
					ctx.Tree = proto.Args524(proto.U32(uint32(env.sess.Userid)))
					hSocialUserProfile(ctx)
					errorType = "System.IO.IOException"
					want = map[string]string{
						"zh": "卡册记录读取失败",
						"en": "Could not read the card album record",
						"ru": "Не удалось прочитать запись в альбоме карточек",
					}[language]
				}
				body, present, _, failure := ctx.replyCapture.snapshot()
				if !present || !failure || !bytes.Equal(body, proto.BuildFailureEnvelope(ctx.CallID, errorType, want)) {
					t.Fatalf("failure envelope: got %q, want %q (%s)", body, want, errorType)
				}
			})
		}
	}
}
