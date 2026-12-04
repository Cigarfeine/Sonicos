package welcome

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SafwanGanz/Sonicos/internal/functions/moderation"
	"github.com/SafwanGanz/Sonicos/internal/functions/welcomecard"
	"github.com/polymorfa/hypermeow"
	"github.com/polymorfa/hypermeow/proto/waE2E"
	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
	_ "golang.org/x/image/webp"
	"google.golang.org/protobuf/proto"
)

const (
	fallbackMemberName = "New Member"
	fallbackGroupName  = "the group"
	joinDedupWindow    = 5 * time.Minute
)

type SettingsStore interface {
	GetWelcomeSettings(ctx context.Context, groupJID string) (moderation.WelcomeSettings, error)
}

type avatarEntry struct {
	id   string
	data []byte
}

type Service struct {
	client *whatsmeow.Client
	store  SettingsStore
	logger *slog.Logger
	http   *http.Client

	avatarMu    sync.Mutex
	avatarCache map[string]avatarEntry

	seenMu sync.Mutex
	seen   map[string]time.Time
}

func NewService(client *whatsmeow.Client, store SettingsStore, logger *slog.Logger) *Service {
	if client == nil || store == nil || logger == nil {
		return nil
	}
	return &Service{
		client:      client,
		store:       store,
		logger:      logger,
		http:        &http.Client{Timeout: 20 * time.Second},
		avatarCache: make(map[string]avatarEntry),
		seen:        make(map[string]time.Time),
	}
}

func (s *Service) HandleGroupInfo(ctx context.Context, evt *events.GroupInfo) error {
	if s == nil || s.client == nil || s.store == nil || evt == nil || len(evt.Join) == 0 {
		return nil
	}

	groupJID := evt.JID.String()
	settings, err := s.store.GetWelcomeSettings(ctx, groupJID)
	if err != nil {
		s.logger.Error("get welcome settings", "group", groupJID, "error", err)
		return nil
	}
	if !settings.Enabled {
		return nil
	}

	if s.isDuplicateJoin(evt) {
		return nil
	}

	groupInfo := s.fetchGroupInfo(ctx, evt)
	groupName := groupNameFrom(groupInfo, evt)

	for _, joinJID := range evt.Join {
		if s.isSelf(joinJID) {
			continue
		}
		s.welcomeMember(ctx, evt.JID, joinJID, groupInfo, groupName, settings.CustomText)
	}

	return nil
}

func (s *Service) welcomeMember(ctx context.Context, groupJID types.JID, joinJID types.JID, groupInfo *types.GroupInfo, groupName, customText string) {
	memberName := s.resolveMemberName(ctx, joinJID)
	mentionJID := s.resolveMentionJID(ctx, joinJID, groupInfo)

	avatarBytes := s.getAvatarBytes(ctx, joinJID)

	eyebrow := "Welcome To"
	if strings.TrimSpace(customText) != "" {
		eyebrow = customText
	}

	pngData, err := welcomecard.GeneratePNG(welcomecard.Options{
		Width:       1000,
		Height:      1080,
		Scale:       1,
		Eyebrow:     eyebrow,
		GroupName:   groupName,
		MemberName:  memberName,
		AvatarBytes: avatarBytes,
	})
	if err != nil {
		s.logger.Error("generate welcome card", "group", groupJID.String(), "user", joinJID.String(), "error", err)
		return
	}

	caption := buildCaption(memberName)
	if err := s.sendWelcomeImage(ctx, groupJID, pngData, caption, mentionJID); err != nil {
		s.logger.Error("send welcome card", "group", groupJID.String(), "user", joinJID.String(), "error", err)
	}
}

func (s *Service) sendWelcomeText(ctx context.Context, chatJID types.JID, text, mentionJID string) error {
	msg := &waE2E.ExtendedTextMessage{
		Text: proto.String(text),
	}
	if mentionJID != "" {
		msg.ContextInfo = &waE2E.ContextInfo{MentionedJID: []string{mentionJID}}
	}
	_, err := s.client.SendMessage(ctx, chatJID, &waE2E.Message{ExtendedTextMessage: msg})
	return err
}

func buildCaption(memberName string) string {
	return fmt.Sprintf("@%s\n\nWelcome to the group! Glad to have you here.\n\nPlease take a moment to read the group description for important information and group guidelines.", memberName)
}

func (s *Service) sendWelcomeImage(ctx context.Context, chatJID types.JID, pngData []byte, caption string, mentionJID string) error {
	upload, err := s.client.Upload(ctx, pngData, whatsmeow.MediaImage)
	if err != nil {
		return fmt.Errorf("upload welcome image: %w", err)
	}

	msg := &waE2E.ImageMessage{
		URL:               proto.String(upload.URL),
		Mimetype:          proto.String("image/png"),
		FileSHA256:        upload.FileSHA256,
		FileLength:        proto.Uint64(upload.FileLength),
		MediaKey:          upload.MediaKey,
		FileEncSHA256:     upload.FileEncSHA256,
		DirectPath:        proto.String(upload.DirectPath),
		MediaKeyTimestamp: proto.Int64(time.Now().Unix()),
		Caption:           proto.String(caption),
	}
	if mentionJID != "" {
		msg.ContextInfo = &waE2E.ContextInfo{MentionedJID: []string{mentionJID}}
	}

	_, err = s.client.SendMessage(ctx, chatJID, &waE2E.Message{ImageMessage: msg})
	return err
}

// resolveMemberName returns the member's WhatsApp profile display name
// (PushName) only. Local address-book names (FullName/FirstName) and internal
// identifiers (JID/LID/phone) are never used as the visible name.
func (s *Service) resolveMemberName(ctx context.Context, joinJID types.JID) string {
	for _, candidate := range s.nameCandidates(ctx, joinJID) {
		if candidate.IsEmpty() {
			continue
		}
		info, err := s.client.Store.Contacts.GetContact(ctx, candidate)
		if err != nil {
			s.logger.Debug("get contact for welcome PushName", "user", candidate.String(), "error", err)
			continue
		}
		if name := strings.TrimSpace(info.PushName); name != "" {
			return name
		}
	}
	s.logger.Debug("PushName unavailable for welcome; using fallback", "user", joinJID.String())
	return fallbackMemberName
}

// nameCandidates returns the JIDs worth checking in the contact store for a
// given participant, covering both the phone (PN) and LID identities.
func (s *Service) nameCandidates(ctx context.Context, joinJID types.JID) []types.JID {
	candidates := []types.JID{joinJID.ToNonAD()}
	if joinJID.Server == types.HiddenUserServer {
		if pn, err := s.client.Store.LIDs.GetPNForLID(ctx, joinJID.ToNonAD()); err == nil && !pn.IsEmpty() {
			candidates = append(candidates, pn.ToNonAD())
		}
	} else {
		if lid, err := s.client.Store.LIDs.GetLIDForPN(ctx, joinJID.ToNonAD()); err == nil && !lid.IsEmpty() {
			candidates = append(candidates, lid.ToNonAD())
		}
	}
	return candidates
}

// resolveMentionJID returns the identity WhatsApp expects in MentionedJID so the
// @mention tags the exact participant who joined. It prefers the participant's
// primary group JID (LID or phone, as the group uses it) and falls back to
// resolving a LID to its phone number (PN).
func (s *Service) resolveMentionJID(ctx context.Context, joinJID types.JID, groupInfo *types.GroupInfo) string {
	if groupInfo != nil {
		for _, p := range groupInfo.Participants {
			if sameParticipant(p, joinJID) && !p.JID.IsEmpty() {
				return p.JID.String()
			}
		}
	}
	jid := joinJID.ToNonAD()
	if jid.Server == types.HiddenUserServer {
		if pn, err := s.client.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
			jid = pn.ToNonAD()
		}
	}
	return jid.String()
}

func sameParticipant(p types.GroupParticipant, jid types.JID) bool {
	j := jid.ToNonAD()
	if j.IsEmpty() {
		return false
	}
	return p.JID.ToNonAD() == j || p.LID.ToNonAD() == j || p.PhoneNumber.ToNonAD() == j
}

func (s *Service) fetchGroupInfo(ctx context.Context, evt *events.GroupInfo) *types.GroupInfo {
	info, err := s.client.GetGroupInfo(ctx, evt.JID)
	if err != nil {
		s.logger.Debug("get group info for welcome failed", "group", evt.JID.String(), "error", err)
		return nil
	}
	return info
}

func groupNameFrom(info *types.GroupInfo, evt *events.GroupInfo) string {
	if info != nil && strings.TrimSpace(info.Name) != "" {
		return info.Name
	}
	if evt.Name != nil && strings.TrimSpace(evt.Name.Name) != "" {
		return evt.Name.Name
	}
	return fallbackGroupName
}

func (s *Service) getAvatarBytes(ctx context.Context, jid types.JID) []byte {
	lookup := s.avatarLookupJID(ctx, jid)
	key := lookup.String()

	s.avatarMu.Lock()
	cached := s.avatarCache[key]
	s.avatarMu.Unlock()

	params := &whatsmeow.GetProfilePictureParams{Preview: false, ExistingID: cached.id}
	pic, err := s.client.GetProfilePictureInfo(ctx, lookup, params)
	if err != nil {
		s.logger.Warn("profile picture lookup failed", "user", key, "error", err)
		return cached.data
	}
	if pic == nil || pic.URL == "" {
		// nil means unchanged since cached.id; empty URL means no picture exists.
		s.logger.Debug("no new profile picture available", "user", key)
		return cached.data
	}

	data, err := s.downloadAvatar(ctx, pic.URL)
	if err != nil {
		s.logger.Warn("profile picture download failed", "user", key, "error", err)
		return cached.data
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		s.logger.Warn("profile picture decode failed; using fallback", "user", key, "error", err)
		return cached.data
	}

	s.avatarMu.Lock()
	s.avatarCache[key] = avatarEntry{id: pic.ID, data: data}
	s.avatarMu.Unlock()
	return data
}

// avatarLookupJID resolves the identity used for profile-picture lookup,
// preferring the phone number (PN) and resolving LID-based participants.
func (s *Service) avatarLookupJID(ctx context.Context, jid types.JID) types.JID {
	j := jid.ToNonAD()
	if j.Server == types.HiddenUserServer {
		if pn, err := s.client.Store.LIDs.GetPNForLID(ctx, j); err == nil && !pn.IsEmpty() {
			return pn.ToNonAD()
		}
	}
	return j
}

func (s *Service) downloadAvatar(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("avatar fetch status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 16<<20))
}

func (s *Service) isSelf(jid types.JID) bool {
	if s.client.Store == nil || s.client.Store.ID == nil {
		return false
	}
	return jid.ToNonAD() == s.client.Store.ID.ToNonAD()
}

func (s *Service) isDuplicateJoin(evt *events.GroupInfo) bool {
	key := joinKey(evt)
	now := time.Now()

	s.seenMu.Lock()
	defer s.seenMu.Unlock()

	if last, ok := s.seen[key]; ok && now.Sub(last) < joinDedupWindow {
		return true
	}
	s.seen[key] = now
	for k, t := range s.seen {
		if now.Sub(t) >= joinDedupWindow {
			delete(s.seen, k)
		}
	}
	return false
}

func joinKey(evt *events.GroupInfo) string {
	ids := make([]string, 0, len(evt.Join))
	for _, j := range evt.Join {
		ids = append(ids, j.ToNonAD().String())
	}
	sort.Strings(ids)
	return evt.JID.String() + "|" + strings.Join(ids, ",") + "|" + evt.Timestamp.UTC().Format(time.RFC3339)
}
