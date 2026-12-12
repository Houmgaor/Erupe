package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/mux"
	"go.uber.org/zap"
)

// Shop and event-quest editing (#16): the last two operator tasks that still
// needed psql. They mirror what the content files do — shop_items and
// event_quests can also be edited as <table>/*.json and reloaded — but they
// work one row at a time, which is what an operator does while a server is
// running.
//
// Two principles run through both:
//
//   - Ids are the game's, not ours. A shop row id is a quest-item hash the
//     client may already have a purchase counter for, so it is given, never
//     generated, and it is immutable once the row exists. An event quest id
//     is what distinguishes "the same quest, next rotation" from "a new
//     quest", so it is immutable too.
//   - Nothing is clamped silently. The client truncates an item shop to 256
//     rows (maxItemShopRows in the channel server), so a shop that grows past
//     that is reported in the reply instead of being quietly cut off.

// maxItemShopRows mirrors the client-side cap in
// server/channelserver/handlers_shop.go. It is restated rather than imported
// so this package does not depend on the channel server, and a test pins the
// two values together.
const maxItemShopRows = 256

// ── Shops ───────────────────────────────────────────────────────────────────

// shopScope parses the {shopType}/{shopID} pair shared by the shop routes.
func shopScope(r *http.Request) (uint8, uint32, bool) {
	shopType, errT := strconv.ParseUint(mux.Vars(r)["shopType"], 10, 8)
	shopID, errID := strconv.ParseUint(mux.Vars(r)["shopID"], 10, 32)
	if errT != nil || errID != nil {
		return 0, 0, false
	}
	return uint8(shopType), uint32(shopID), true
}

// ShopTabResponse is the GET /v2/admin/shops/{type}/{id} payload.
type ShopTabResponse struct {
	ShopType    uint8         `json:"shopType"`
	ShopID      uint32        `json:"shopID"`
	Items       []ShopItemRow `json:"items"`
	MaxItemRows int           `json:"maxItemRows"`
	// Truncated is true when players cannot see the whole tab: the client
	// keeps the first 256 rows in the order this reply lists them, and the
	// rows past that point are the expensive ones. Reported, never fixed
	// quietly: the operator decides which listing to move to another tab.
	Truncated bool `json:"truncated"`
}

// AdminListShop handles GET /v2/admin/shops/{shopType}/{shopID}.
func (s *APIServer) AdminListShop(w http.ResponseWriter, r *http.Request) {
	shopType, shopID, ok := shopScope(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "shopType must be 0-255 and shopID a number")
		return
	}
	items, err := s.adminRepo.QueryShopItems(r.Context(), shopType, shopID)
	if err != nil {
		s.logger.Error("Admin: list shop failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, ShopTabResponse{
		ShopType:    shopType,
		ShopID:      shopID,
		Items:       items,
		MaxItemRows: maxItemShopRows,
		Truncated:   len(items) > maxItemShopRows,
	})
}

// validateShopItem checks a body against what the database columns can hold
// and what the protocol can send. Run before any write, so a rejected row
// leaves the table untouched.
func validateShopItem(item ShopItemRow) error {
	if item.ID == 0 {
		return errors.New("id is required: it is the row's item hash")
	}
	if item.ItemID == 0 {
		return errors.New("itemId is required")
	}
	if item.Quantity == 0 {
		return errors.New("quantity must be at least 1")
	}
	if item.StoreLevel != nil && *item.StoreLevel > 255 {
		return errors.New("storeLevel must be 0-255")
	}
	return nil
}

// decodeShopItem reads a shop row body, defaulting the optional fields the
// protocol always sends to zero rather than NULL.
func decodeShopItem(w http.ResponseWriter, r *http.Request) (ShopItemRow, bool) {
	var item ShopItemRow
	if !decodeBody(w, r, &item) {
		return item, false
	}
	if item.Quantity == 0 {
		item.Quantity = 1
	}
	return item, true
}

// AdminCreateShopItem handles POST /v2/admin/shops/{shopType}/{shopID}.
func (s *APIServer) AdminCreateShopItem(w http.ResponseWriter, r *http.Request) {
	shopType, shopID, ok := shopScope(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "shopType must be 0-255 and shopID a number")
		return
	}
	item, ok := decodeShopItem(w, r)
	if !ok {
		return
	}
	if err := validateShopItem(item); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	exists, err := s.adminRepo.ShopItemExists(r.Context(), item.ID)
	if err != nil {
		s.logger.Error("Admin: check shop item failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	if exists {
		writeError(w, http.StatusConflict, "already_exists",
			fmt.Sprintf("A shop row with id %d exists; use PATCH to change it", item.ID))
		return
	}
	if err := s.adminRepo.InsertShopItem(r.Context(), shopType, shopID, item); err != nil {
		// A concurrent insert can still lose the race between the check and
		// the insert; a unique violation reported as a conflict keeps the
		// answer the same either way.
		if isUniqueViolation(err) {
			writeError(w, http.StatusConflict, "already_exists",
				fmt.Sprintf("A shop row with id %d exists; use PATCH to change it", item.ID))
			return
		}
		s.logger.Error("Admin: create shop item failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "create shop item",
		zap.Uint8("shopType", shopType), zap.Uint32("shopID", shopID),
		zap.Uint32("id", item.ID), zap.Uint32("itemId", item.ItemID), zap.Uint32("cost", item.Cost))
	s.warnIfShopFull(r.Context(), shopType, shopID)
	writeJSON(w, http.StatusCreated, item)
}

// AdminUpdateShopItem handles PATCH /v2/admin/shops/{shopType}/{shopID}/{id}.
// The row keeps its id and its tab; only the fields that decide what players
// see change.
func (s *APIServer) AdminUpdateShopItem(w http.ResponseWriter, r *http.Request) {
	shopType, shopID, ok := shopScope(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "shopType must be 0-255 and shopID a number")
		return
	}
	id64, err := strconv.ParseUint(mux.Vars(r)["id"], 10, 32)
	if err != nil || id64 == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "id must be a number")
		return
	}
	id := uint32(id64)
	item, ok := decodeShopItem(w, r)
	if !ok {
		return
	}
	if item.ID == 0 {
		item.ID = id
	}
	if item.ID != id {
		writeError(w, http.StatusBadRequest, "invalid_request", "id cannot be changed")
		return
	}
	// The route carries the tab; a row outside it is a 404 so a misplaced id
	// cannot be edited through the wrong shop.
	inTab, err := s.shopItemInTab(r.Context(), id, shopType, shopID)
	if err != nil {
		s.logger.Error("Admin: check shop item failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	if !inTab {
		writeError(w, http.StatusNotFound, "not_found", "No such item in this shop")
		return
	}
	if item.ItemID == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "itemId is required")
		return
	}
	if item.Quantity == 0 {
		item.Quantity = 1
	}
	if item.StoreLevel != nil && *item.StoreLevel > 255 {
		writeError(w, http.StatusBadRequest, "invalid_request", "storeLevel must be 0-255")
		return
	}
	if err := s.adminRepo.UpdateShopItem(r.Context(), item); err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "not_found", "No such item in this shop")
			return
		}
		s.logger.Error("Admin: update shop item failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "update shop item",
		zap.Uint8("shopType", shopType), zap.Uint32("shopID", shopID),
		zap.Uint32("id", id), zap.Uint32("itemId", item.ItemID), zap.Uint32("cost", item.Cost))
	writeJSON(w, http.StatusOK, item)
}

// AdminDeleteShopItem handles DELETE /v2/admin/shops/{shopType}/{shopID}/{id}.
func (s *APIServer) AdminDeleteShopItem(w http.ResponseWriter, r *http.Request) {
	shopType, shopID, ok := shopScope(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_request", "shopType must be 0-255 and shopID a number")
		return
	}
	id64, err := strconv.ParseUint(mux.Vars(r)["id"], 10, 32)
	if err != nil || id64 == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "id must be a number")
		return
	}
	id := uint32(id64)
	inTab, err := s.shopItemInTab(r.Context(), id, shopType, shopID)
	if err != nil {
		s.logger.Error("Admin: check shop item failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	if !inTab {
		writeError(w, http.StatusNotFound, "not_found", "No such item in this shop")
		return
	}
	if err := s.adminRepo.DeleteShopItem(r.Context(), id); err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusNotFound, "not_found", "No such item in this shop")
			return
		}
		s.logger.Error("Admin: delete shop item failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "delete shop item",
		zap.Uint8("shopType", shopType), zap.Uint32("shopID", shopID), zap.Uint32("id", id))
	w.WriteHeader(http.StatusNoContent)
}

// shopItemInTab reports whether id is a row of this tab. Costs one scan of
// the tab, which the list route does anyway.
func (s *APIServer) shopItemInTab(ctx context.Context, id uint32, shopType uint8, shopID uint32) (bool, error) {
	items, err := s.adminRepo.QueryShopItems(ctx, shopType, shopID)
	if err != nil {
		return false, err
	}
	for i := range items {
		if items[i].ID == id {
			return true, nil
		}
	}
	return false, nil
}

// warnIfShopFull logs when a write leaves a tab above the client cap, so an
// operator who edits through the API sees why the last rows stopped showing
// up in game. It never changes the write: hiding the last row a player just
// bought would be worse than a warning.
func (s *APIServer) warnIfShopFull(ctx context.Context, shopType uint8, shopID uint32) {
	items, err := s.adminRepo.QueryShopItems(ctx, shopType, shopID)
	if err != nil {
		return
	}
	if len(items) > maxItemShopRows {
		s.logger.Warn("Admin: shop tab exceeds the client row cap; players only see the first rows",
			zap.Uint8("shopType", shopType), zap.Uint32("shopID", shopID),
			zap.Int("rows", len(items)), zap.Int("visibleRows", maxItemShopRows))
	}
}

// isUniqueViolation is true for a PostgreSQL unique/primary-key violation
// (SQLSTATE 23505) without importing the driver's error type.
func isUniqueViolation(err error) bool {
	type sqlStater interface{ SQLState() string }
	var se sqlStater
	return errors.As(err, &se) && se.SQLState() == "23505"
}

// ── Event quests ────────────────────────────────────────────────────────────

// AdminListEventQuests handles GET /v2/admin/event-quests.
func (s *APIServer) AdminListEventQuests(w http.ResponseWriter, r *http.Request) {
	rows, err := s.adminRepo.QueryEventQuests(r.Context())
	if err != nil {
		s.logger.Error("Admin: list event quests failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// AdminUpdateEventQuest handles PATCH /v2/admin/event-quests/{id}: a partial
// update of one row. The start time shifts the whole rotation for that row;
// active/inactive days set its period.
func (s *APIServer) AdminUpdateEventQuest(w http.ResponseWriter, r *http.Request) {
	id64, err := strconv.ParseUint(mux.Vars(r)["id"], 10, 32)
	if err != nil || id64 == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "id must be a number")
		return
	}
	var row EventQuestRow
	if !decodeBody(w, r, &row) {
		return
	}
	row.ID = uint32(id64)
	if err := validateEventQuest(row); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if err := s.adminRepo.UpdateEventQuest(r.Context(), row); err != nil {
		if isNotFound(err) || errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "No such event quest")
			return
		}
		s.logger.Error("Admin: update event quest failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	fields := []zap.Field{zap.Uint32("id", row.ID)}
	if row.StartTime != nil {
		fields = append(fields, zap.String("startTime", row.StartTime.Format(time.RFC3339)))
	}
	if row.ActiveDays != nil {
		fields = append(fields, zap.Int("activeDays", *row.ActiveDays))
	}
	if row.InactiveDays != nil {
		fields = append(fields, zap.Int("inactiveDays", *row.InactiveDays))
	}
	s.audit(r, "update event quest", fields...)
	writeJSON(w, http.StatusOK, row)
}

// ResetEventQuestsBody is the POST /v2/admin/event-quests/reset body:
// {"startTime": "<RFC 3339>"}, optional (defaults to now).
type ResetEventQuestsBody struct {
	StartTime *time.Time `json:"startTime"`
}

// AdminResetEventQuests handles POST /v2/admin/event-quests/reset: sets one
// start time on every row, which restarts the rotation for the whole table.
// This is the recurring operator task — "put the event quests back up from
// Monday" — and doing it row by row by hand is where the mistakes happen.
func (s *APIServer) AdminResetEventQuests(w http.ResponseWriter, r *http.Request) {
	var body ResetEventQuestsBody
	// An empty body is valid and means "now", so EOF is not an error here.
	if !decodeOptionalBody(w, r, &body) {
		return
	}
	start := time.Now().UTC()
	if body.StartTime != nil {
		start = *body.StartTime
	}
	n, err := s.adminRepo.ResetEventQuestStartTimes(r.Context(), start)
	if err != nil {
		s.logger.Error("Admin: reset event quests failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	s.audit(r, "reset event quests",
		zap.String("startTime", start.Format(time.RFC3339)), zap.Int64("rows", n))
	writeJSON(w, http.StatusOK, map[string]interface{}{"startTime": start, "rows": n})
}

// validateEventQuest rejects values the client cannot render or the columns
// cannot hold. A negative period would make the quest never active, which
// looks like "the event vanished" rather than "the period is wrong".
func validateEventQuest(row EventQuestRow) error {
	if row.ActiveDays != nil && *row.ActiveDays < 0 {
		return errors.New("activeDays cannot be negative")
	}
	if row.InactiveDays != nil && *row.InactiveDays < 0 {
		return errors.New("inactiveDays cannot be negative")
	}
	if row.MaxPlayers != nil && *row.MaxPlayers == 0 {
		return errors.New("maxPlayers must be at least 1")
	}
	if row.QuestID != nil && *row.QuestID < 0 {
		return errors.New("questId cannot be negative")
	}
	// questType is a uint8, so the JSON decoder already refuses anything
	// outside 0-255; no check is needed (and staticcheck rightly flags one).
	return nil
}

// decodeOptionalBody behaves like decodeBody but treats an empty body as an
// empty document, for routes where everything has a default.
func decodeOptionalBody(w http.ResponseWriter, r *http.Request, v interface{}) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_request", "Malformed request body")
		return false
	}
	return true
}
