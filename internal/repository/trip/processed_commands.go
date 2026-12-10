package repository

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/maksimkasimovhse/TripGo/internal/infra/postgres/transaction"
)

func (r *TripRepository) TryRecord(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	db := transaction.GetExecutor(ctx, r.pool)
	tag, err := db.Exec(ctx, "INSERT INTO processed_commands (command_id, trip_id) VALUES ($1, $2) ON CONFLICT (command_id) DO NOTHING", commandID, tripID)
	if err != nil {
		return false, fmt.Errorf("record trip command: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
