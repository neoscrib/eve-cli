// Package names resolves documented public EVE identifiers without using credentials.
package names

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Key includes the identifier's domain: group 34 is not inventory type 34.
type Key struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func Valid(k Key) bool {
	n, e := strconv.ParseInt(k.ID, 10, 64)
	return e == nil && n > 0 && strconv.FormatInt(n, 10) == k.ID && supported(k.Kind)
}
func supported(kind string) bool {
	switch kind {
	case "inventory_type", "character", "corporation", "alliance", "faction", "region", "constellation", "solar_system", "station", "group", "category", "entity", "attribute", "effect", "market_group", "race", "bloodline", "ancestry":
		return true
	}
	return false
}
func Static(kind string) bool {
	switch kind {
	case "inventory_type", "group", "category", "region", "constellation", "solar_system", "station", "faction", "attribute", "effect", "market_group", "race", "bloodline", "ancestry":
		return true
	}
	return false
}

// FieldKey recognizes semantic references, not arbitrary *_id values or numeric ranges.
func FieldKey(field string, value any, row map[string]any) (Key, bool) {
	if strings.HasSuffix(field, "_ids") {
		field = strings.TrimSuffix(field, "s")
	}
	kind := ""
	switch field {
	case "type_id", "skill_id", "ship_type_id":
		kind = "inventory_type"
	case "from_id":
		switch row["from_type"] {
		case "agent":
			kind = "character"
		case "npc_corp":
			kind = "corporation"
		case "faction":
			kind = "faction"
		}
	case "character_id", "installer_id", "sender_id":
		kind = "character"
	case "corporation_id":
		kind = "corporation"
	case "alliance_id":
		kind = "alliance"
	case "faction_id":
		kind = "faction"
	case "region_id":
		kind = "region"
	case "constellation_id":
		kind = "constellation"
	case "system_id", "solar_system_id":
		kind = "solar_system"
	case "station_id":
		kind = "station"
	case "attribute_id":
		kind = "attribute"
	case "effect_id":
		kind = "effect"
	case "market_group_id":
		kind = "market_group"
	case "parent_group_id":
		if _, ok := row["market_group_id"]; ok {
			kind = "market_group"
		}
	case "race_id":
		kind = "race"
	case "bloodline_id":
		kind = "bloodline"
	case "ancestry_id":
		kind = "ancestry"
	case "types":
		if _, ok := row["group_id"]; ok {
			kind = "inventory_type"
		}
		if _, ok := row["market_group_id"]; ok {
			kind = "inventory_type"
		}
	case "groups":
		if _, ok := row["category_id"]; ok {
			kind = "group"
		}
	case "group_id":
		kind = "group"
	case "category_id":
		kind = "category"
	case "owner_id", "issuer_id", "acceptor_id", "recipient_id", "contact_id", "entity_id", "first_party_id", "second_party_id":
		kind = "entity"
	case "location_id":
		switch row["location_type"] {
		case "station":
			kind = "station"
		case "solar_system":
			kind = "solar_system"
		case "item":
			return Key{}, false
		default:
			kind = "entity"
		}
	}
	if kind == "" && strings.HasSuffix(field, "_attribute_id") {
		kind = "attribute"
	}
	if kind == "" && strings.HasSuffix(field, "_type_id") {
		kind = "inventory_type"
	}
	var id string
	switch v := value.(type) {
	case json.Number:
		id = v.String()
	case string:
		id = v
	default:
		return Key{}, false
	}
	k := Key{Kind: kind, ID: id}
	return k, Valid(k)
}
