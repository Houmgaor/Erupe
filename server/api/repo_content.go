package api

import (
	"context"
	"errors"
	"time"
)

// ShopItemRow is one shop_items row as the operator editor sees it. The
// pointers on the optional fields separate "not sent" from "set to zero" in
// a PATCH body; the read path fills every one of them.
type ShopItemRow struct {
	ID          uint32  `db:"id" json:"id"`
	ItemID      uint32  `db:"item_id" json:"itemId"`
	Cost        uint32  `db:"cost" json:"cost"`
	Quantity    uint16  `db:"quantity" json:"quantity"`
	MinHR       *uint16 `db:"min_hr" json:"minHr"`
	MinSR       *uint16 `db:"min_sr" json:"minSr"`
	MinGR       *uint16 `db:"min_gr" json:"minGr"`
	StoreLevel  *uint16 `db:"store_level" json:"storeLevel"`
	MaxQuantity *uint16 `db:"max_quantity" json:"maxQuantity"`
	RoadFloors  *uint16 `db:"road_floors" json:"roadFloors"`
	RoadFatalis *uint16 `db:"road_fatalis" json:"roadFatalis"`
}

// EventQuestRow is one event_quests row. The pointers are the PATCH
// semantics: nil means "leave as is".
type EventQuestRow struct {
	ID           uint32     `db:"id" json:"id"`
	QuestType    *uint8     `db:"quest_type" json:"questType"`
	QuestID      *int       `db:"quest_id" json:"questId"`
	MaxPlayers   *uint8     `db:"max_players" json:"maxPlayers"`
	Mark         *uint32    `db:"mark" json:"mark"`
	Flags        *int       `db:"flags" json:"flags"`
	StartTime    *time.Time `db:"start_time" json:"startTime"`
	ActiveDays   *int       `db:"active_days" json:"activeDays"`
	InactiveDays *int       `db:"inactive_days" json:"inactiveDays"`
}

// Shop row writes. Reads go through the channel server's ShopRepo, because
// what a player sees is the truth an operator wants to check; these are the
// few statements an editor needs that no player path has any use for.
//
// Nothing here runs ten times a second, so the cost of a table scan by
// shop_type/shop_id does not earn an index: shop_items only records the
// purchase side (shop_items_bought).

const shopItemColumns = `id, item_id, cost, quantity, min_hr, min_sr, min_gr,
	store_level, max_quantity, road_floors, road_fatalis`

// QueryShopItems lists the rows of one shop tab.
func (r *apiAdminRepository) QueryShopItems(ctx context.Context, shopType uint8, shopID uint32) ([]ShopItemRow, error) {
	rows := []ShopItemRow{}
	err := r.db.SelectContext(ctx, &rows, `SELECT `+shopItemColumns+`
		FROM shop_items WHERE shop_type=$1 AND shop_id=$2
		ORDER BY cost ASC, id ASC`, shopType, shopID)
	return rows, err
}

// ShopItemExists reports whether a row id is already taken. Row ids are
// matched against a persistent purchase counter, so an id reused for another
// item would hand a player their old count on the new item.
func (r *apiAdminRepository) ShopItemExists(ctx context.Context, id uint32) (bool, error) {
	var n int
	err := r.db.GetContext(ctx, &n, `SELECT count(*) FROM shop_items WHERE id=$1`, id)
	return n > 0, err
}

// InsertShopItem adds one shop row.
func (r *apiAdminRepository) InsertShopItem(ctx context.Context, shopType uint8, shopID uint32, item ShopItemRow) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO shop_items
		(id, shop_type, shop_id, item_id, cost, quantity, min_hr, min_sr, min_gr,
		 store_level, max_quantity, road_floors, road_fatalis)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		item.ID, shopType, shopID, item.ItemID, item.Cost, item.Quantity,
		item.MinHR, item.MinSR, item.MinGR, item.StoreLevel, item.MaxQuantity,
		item.RoadFloors, item.RoadFatalis)
	return err
}

// UpdateShopItem replaces the fields an editor may change. item_id, cost,
// quantity and the requirements decide what players see; the row stays in its
// tab (shop_type/shop_id) and keeps its id so purchase counters stay attached.
func (r *apiAdminRepository) UpdateShopItem(ctx context.Context, item ShopItemRow) error {
	res, err := r.db.ExecContext(ctx, `UPDATE shop_items SET
		item_id=$2, cost=$3, quantity=$4, min_hr=$5, min_sr=$6, min_gr=$7,
		store_level=$8, max_quantity=$9, road_floors=$10, road_fatalis=$11
		WHERE id=$1`,
		item.ID, item.ItemID, item.Cost, item.Quantity,
		item.MinHR, item.MinSR, item.MinGR, item.StoreLevel, item.MaxQuantity,
		item.RoadFloors, item.RoadFatalis)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}

// DeleteShopItem removes a row. Its purchase counters go with it: leaving
// them behind would hand the next row reusing that id a phantom "already
// bought" count.
func (r *apiAdminRepository) DeleteShopItem(ctx context.Context, id uint32) error {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM shop_items WHERE id=$1`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM shop_items_bought WHERE shop_item_id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ── Event quests ────────────────────────────────────────────────────────────

const eventQuestColumns = `id, quest_type, quest_id, max_players, mark, flags,
	start_time, active_days, inactive_days`

// QueryEventQuests lists every event quest row, in the order the channel
// server serves them.
func (r *apiAdminRepository) QueryEventQuests(ctx context.Context) ([]EventQuestRow, error) {
	rows := []EventQuestRow{}
	err := r.db.SelectContext(ctx, &rows, `SELECT `+eventQuestColumns+`
		FROM event_quests ORDER BY quest_id, id`)
	return rows, err
}

// UpdateEventQuest changes one row. The id and the rotation period are what
// the client keys on, so they are kept; an editor changes the quest, the
// player limits and the start time (which shifts the whole cycle).
func (r *apiAdminRepository) UpdateEventQuest(ctx context.Context, row EventQuestRow) error {
	var maxPlayers, mark, flags, active, inactive *int
	if row.MaxPlayers != nil {
		maxPlayers = intPtr(int(*row.MaxPlayers))
	}
	if row.Mark != nil {
		mark = intPtr(int(*row.Mark))
	}
	if row.Flags != nil {
		flags = intPtr(*row.Flags)
	}
	if row.ActiveDays != nil {
		active = intPtr(*row.ActiveDays)
	}
	if row.InactiveDays != nil {
		inactive = intPtr(*row.InactiveDays)
	}
	res, err := r.db.ExecContext(ctx, `UPDATE event_quests SET
		quest_type=COALESCE($2, quest_type),
		quest_id=COALESCE($3, quest_id),
		max_players=COALESCE($4, max_players),
		mark=COALESCE($5, mark),
		flags=COALESCE($6, flags),
		start_time=COALESCE($7, start_time),
		active_days=COALESCE($8, active_days),
		inactive_days=COALESCE($9, inactive_days)
		WHERE id=$1`,
		row.ID, row.QuestType, row.QuestID, maxPlayers, mark, flags,
		row.StartTime, active, inactive)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}

// ResetEventQuestStartTimes sets start_time to the same instant on every row,
// which restarts the rotation from that point for the whole table. Returns
// the number of rows changed.
func (r *apiAdminRepository) ResetEventQuestStartTimes(ctx context.Context, start time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE event_quests SET start_time=$1`, start)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// errNotFound lets the handlers tell "no such row" from a real failure
// without importing database/sql into the interface.
var errNotFound = errors.New("row not found")

func intPtr(v int) *int { return &v }
