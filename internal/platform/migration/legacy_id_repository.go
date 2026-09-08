package migration

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

type LegacyIDRepository struct {
	db database.DBTX
}

func NewLegacyIDRepository(db database.DBTX) *LegacyIDRepository {
	return &LegacyIDRepository{db: db}
}

func (repository *LegacyIDRepository) Resolve(
	ctx context.Context,
	request LegacyIDMappingRequest,
) (LegacyIDResolution, error) {
	if repository == nil || repository.db == nil {
		return LegacyIDResolution{}, ErrLegacyIDStoreUnavailable
	}
	if err := request.Validate(); err != nil {
		return LegacyIDResolution{}, err
	}

	stored, err := scanLegacyIDMapping(repository.db.QueryRow(ctx, `
		INSERT INTO shared.legacy_id_mappings (
			source_system,source_entity_type,source_id,target_entity_type,
			target_id,mapping_method,created_by_run_id
		) VALUES ($1,$2,$3,$4,$5::uuid,$6,$7::uuid)
		ON CONFLICT (source_system,source_entity_type,source_id,target_entity_type)
		DO NOTHING
		RETURNING id::text,source_system,source_entity_type,source_id,
			target_entity_type,target_id::text,mapping_method,
			created_by_run_id::text,created_at`,
		request.Key.SourceSystem,
		request.Key.SourceEntity,
		request.Key.SourceID,
		request.Key.TargetEntity,
		request.TargetID,
		request.Method,
		request.CreatedByRunID,
	))
	if err == nil {
		return LegacyIDResolution{Mapping: stored}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return LegacyIDResolution{}, legacyIDStoreError(ctx, "create mapping", err)
	}

	existing, err := repository.lookup(ctx, request.Key)
	if err != nil {
		return LegacyIDResolution{}, err
	}
	if existing.TargetID != request.TargetID || existing.Method != request.Method {
		return LegacyIDResolution{}, ErrLegacyIDMappingConflict
	}
	return LegacyIDResolution{Mapping: existing, Replayed: true}, nil
}

func (repository *LegacyIDRepository) Lookup(
	ctx context.Context,
	key LegacyIDKey,
) (LegacyIDMapping, error) {
	if repository == nil || repository.db == nil {
		return LegacyIDMapping{}, ErrLegacyIDStoreUnavailable
	}
	if err := key.Validate(); err != nil {
		return LegacyIDMapping{}, err
	}
	return repository.lookup(ctx, key)
}

func (repository *LegacyIDRepository) MappingsForTarget(
	ctx context.Context,
	target LegacyIDTarget,
	limit int,
) ([]LegacyIDMapping, error) {
	if repository == nil || repository.db == nil {
		return nil, ErrLegacyIDStoreUnavailable
	}
	if err := target.Validate(); err != nil {
		return nil, err
	}
	if limit < 1 || limit > MaxLegacyIDAliases {
		return nil, invalidLegacyIDField("limit", "must be between 1 and 1000")
	}

	rows, err := repository.db.Query(ctx, `
		SELECT id::text,source_system,source_entity_type,source_id,
			target_entity_type,target_id::text,mapping_method,
			created_by_run_id::text,created_at
		FROM shared.legacy_id_mappings
		WHERE target_entity_type=$1 AND target_id=$2::uuid
		ORDER BY source_system,source_entity_type,source_id
		LIMIT $3`, target.Entity, target.ID, limit)
	if err != nil {
		return nil, legacyIDStoreError(ctx, "list target mappings", err)
	}
	defer rows.Close()

	mappings := make([]LegacyIDMapping, 0)
	for rows.Next() {
		mapping, scanErr := scanLegacyIDMapping(rows)
		if scanErr != nil {
			return nil, legacyIDStoreError(ctx, "scan target mapping", scanErr)
		}
		mappings = append(mappings, mapping)
	}
	if err := rows.Err(); err != nil {
		return nil, legacyIDStoreError(ctx, "list target mappings", err)
	}
	return mappings, nil
}

func (repository *LegacyIDRepository) lookup(
	ctx context.Context,
	key LegacyIDKey,
) (LegacyIDMapping, error) {
	mapping, err := scanLegacyIDMapping(repository.db.QueryRow(ctx, `
		SELECT id::text,source_system,source_entity_type,source_id,
			target_entity_type,target_id::text,mapping_method,
			created_by_run_id::text,created_at
		FROM shared.legacy_id_mappings
		WHERE source_system=$1 AND source_entity_type=$2
			AND source_id=$3 AND target_entity_type=$4`,
		key.SourceSystem,
		key.SourceEntity,
		key.SourceID,
		key.TargetEntity,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return LegacyIDMapping{}, ErrLegacyIDMappingNotFound
	}
	if err != nil {
		return LegacyIDMapping{}, legacyIDStoreError(ctx, "lookup mapping", err)
	}
	return mapping, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanLegacyIDMapping(row rowScanner) (LegacyIDMapping, error) {
	var mapping LegacyIDMapping
	err := row.Scan(
		&mapping.ID,
		&mapping.Key.SourceSystem,
		&mapping.Key.SourceEntity,
		&mapping.Key.SourceID,
		&mapping.Key.TargetEntity,
		&mapping.TargetID,
		&mapping.Method,
		&mapping.CreatedByRunID,
		&mapping.CreatedAt,
	)
	return mapping, err
}

func legacyIDStoreError(ctx context.Context, operation string, err error) error {
	if contextError := ctx.Err(); contextError != nil {
		return fmt.Errorf("%s: %w", operation, contextError)
	}
	return fmt.Errorf("%w: %s", ErrLegacyIDStoreUnavailable, operation)
}
