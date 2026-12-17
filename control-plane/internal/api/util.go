package api

import (
	"encoding/json"
	"strconv"

	"github.com/google/uuid"
)

func nullUUID(id uuid.UUID) uuid.NullUUID { return uuid.NullUUID{UUID: id, Valid: true} }

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func unmarshalJSON(b []byte, v any) error { return json.Unmarshal(b, v) }
