package academy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	AcademyDiscussionThreadCreatedEventType   = "academy.discussion.thread_created.v1"
	AcademyDiscussionThreadUpdatedEventType   = "academy.discussion.thread_updated.v1"
	AcademyDiscussionThreadResolvedEventType  = "academy.discussion.thread_resolved.v1"
	AcademyDiscussionThreadRemovedEventType   = "academy.discussion.thread_removed.v1"
	AcademyDiscussionReplyCreatedEventType    = "academy.discussion.reply_created.v1"
	AcademyDiscussionReplyUpdatedEventType    = "academy.discussion.reply_updated.v1"
	AcademyDiscussionReplyRemovedEventType    = "academy.discussion.reply_removed.v1"
	AcademyDiscussionReactionSetEventType     = "academy.discussion.reaction_set.v1"
	AcademyDiscussionReactionRemovedEventType = "academy.discussion.reaction_removed.v1"
	AcademyDiscussionReplyEndorsedEventType   = "academy.discussion.reply_endorsed.v1"
)

const discussionThreadProjection = `thread.id::text,thread.course_id::text,thread.author_user_id::text,thread.category,thread.status,thread.current_revision_id::text,thread.revision_count,thread.reply_count,thread.created_at,thread.updated_at,thread.resolved_by_user_id::text,thread.resolved_at,thread.removed_by_user_id::text,thread.removal_reason,thread.removed_at,revision.id::text,revision.revision_number,revision.title,revision.content,revision.created_at`
const discussionReplyProjection = `reply.id::text,reply.thread_id::text,reply.course_id::text,reply.author_user_id::text,reply.status,reply.current_revision_id::text,reply.revision_count,reply.created_at,reply.updated_at,reply.removed_by_user_id::text,reply.removal_reason,reply.removed_at,revision.id::text,revision.revision_number,revision.content,revision.created_at`

type PostgreSQLDiscussionStore struct {
	db             AdministrationDatabase
	administration *PostgreSQLAdministrationStore
	attendance     *PostgreSQLAttendanceStore
}

func NewPostgreSQLDiscussionStore(db AdministrationDatabase) *PostgreSQLDiscussionStore {
	return &PostgreSQLDiscussionStore{db: db, administration: NewPostgreSQLAdministrationStore(db), attendance: NewPostgreSQLAttendanceStore(db)}
}

func NewPostgreSQLDiscussionService(db AdministrationDatabase, authorizer AdministrationAuthorizer) (*DiscussionService, error) {
	if db == nil {
		return nil, ErrDiscussionUnavailable
	}
	return NewDiscussionService(NewPostgreSQLDiscussionStore(db), authorizer, randomAcademyIDGenerator{}, utcAdministrationClock{})
}

func (store *PostgreSQLDiscussionStore) FindCourse(ctx context.Context, id CourseID) (Course, error) {
	return store.administration.FindCourse(ctx, id)
}
func (store *PostgreSQLDiscussionStore) FindActiveInstructorAssignment(ctx context.Context, course CourseID, user UserID, at time.Time) (CourseInstructorAssignment, error) {
	return store.administration.FindActiveInstructorAssignment(ctx, course, user, at)
}
func (store *PostgreSQLDiscussionStore) FindDiscussionEnrollment(ctx context.Context, user UserID, course CourseID) (Enrollment, error) {
	return store.attendance.FindAttendanceEnrollment(ctx, user, course)
}

func (store *PostgreSQLDiscussionStore) FindDiscussionThread(ctx context.Context, id DiscussionThreadID, viewer UserID) (DiscussionThread, error) {
	if err := validateDiscussionThreadID(id); err != nil {
		return DiscussionThread{}, err
	}
	value, err := scanDiscussionThread(store.db.QueryRow(ctx, `SELECT `+discussionThreadProjection+` FROM academy.discussion_threads thread JOIN academy.discussion_thread_revisions revision ON revision.id=thread.current_revision_id WHERE thread.id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return DiscussionThread{}, ErrDiscussionNotFound
	}
	if err != nil {
		return DiscussionThread{}, mapAcademyReadError("find discussion thread", err)
	}
	if err := loadThreadArtifacts(ctx, store.db, &value, viewer); err != nil {
		return DiscussionThread{}, err
	}
	return value, nil
}

func (store *PostgreSQLDiscussionStore) FindDiscussionReply(ctx context.Context, id DiscussionReplyID, viewer UserID) (DiscussionReply, error) {
	if err := validateDiscussionReplyID(id); err != nil {
		return DiscussionReply{}, err
	}
	value, err := scanDiscussionReply(store.db.QueryRow(ctx, `SELECT `+discussionReplyProjection+` FROM academy.discussion_replies reply JOIN academy.discussion_reply_revisions revision ON revision.id=reply.current_revision_id WHERE reply.id=$1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return DiscussionReply{}, ErrDiscussionNotFound
	}
	if err != nil {
		return DiscussionReply{}, mapAcademyReadError("find discussion reply", err)
	}
	if err := loadReplyArtifacts(ctx, store.db, &value, viewer); err != nil {
		return DiscussionReply{}, err
	}
	return value, nil
}

func (store *PostgreSQLDiscussionStore) ListDiscussionThreads(ctx context.Context, course CourseID, viewer UserID, category DiscussionCategory, search string, limit, offset int) ([]DiscussionThread, int, error) {
	condition := `thread.course_id=$1::uuid AND thread.status<>'removed' AND ($2='' OR thread.category=$2) AND ($3='' OR revision.title ILIKE '%'||$3||'%' OR revision.content ILIKE '%'||$3||'%')`
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.discussion_threads thread JOIN academy.discussion_thread_revisions revision ON revision.id=thread.current_revision_id WHERE `+condition, course, category, search).Scan(&total); err != nil {
		return nil, 0, mapAcademyReadError("count discussion threads", err)
	}
	rows, err := store.db.Query(ctx, `SELECT thread.id::text FROM academy.discussion_threads thread JOIN academy.discussion_thread_revisions revision ON revision.id=thread.current_revision_id WHERE `+condition+` ORDER BY thread.updated_at DESC,thread.id LIMIT $4 OFFSET $5`, course, category, search, limit, offset)
	if err != nil {
		return nil, 0, mapAcademyReadError("list discussion threads", err)
	}
	defer rows.Close()
	ids := []DiscussionThreadID{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		ids = append(ids, DiscussionThreadID(id))
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	items := make([]DiscussionThread, 0, len(ids))
	for _, id := range ids {
		value, err := store.FindDiscussionThread(ctx, id, viewer)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, value)
	}
	return items, total, nil
}

func (store *PostgreSQLDiscussionStore) ListDiscussionReplies(ctx context.Context, thread DiscussionThreadID, viewer UserID, limit, offset int) ([]DiscussionReply, int, error) {
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.discussion_replies WHERE thread_id=$1::uuid`, thread).Scan(&total); err != nil {
		return nil, 0, mapAcademyReadError("count discussion replies", err)
	}
	rows, err := store.db.Query(ctx, `SELECT id::text FROM academy.discussion_replies WHERE thread_id=$1::uuid ORDER BY created_at,id LIMIT $2 OFFSET $3`, thread, limit, offset)
	if err != nil {
		return nil, 0, mapAcademyReadError("list discussion replies", err)
	}
	defer rows.Close()
	ids := []DiscussionReplyID{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		ids = append(ids, DiscussionReplyID(id))
	}
	items := make([]DiscussionReply, 0, len(ids))
	for _, id := range ids {
		value, err := store.FindDiscussionReply(ctx, id, viewer)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, value)
	}
	return items, total, rows.Err()
}

func (store *PostgreSQLDiscussionStore) CreateDiscussionThread(ctx context.Context, id DiscussionThreadID, revisionID DiscussionThreadRevisionID, mediaIDs []DiscussionMediaID, mentionIDs []DiscussionMentionID, course CourseID, actor UserID, draft DiscussionThreadDraft, at time.Time, access DiscussionAccess) (DiscussionThread, error) {
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := revalidateDiscussionAccess(ctx, tx, course, actor, at, access); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO academy.discussion_threads (id,course_id,author_user_id,category,status,current_revision_id,revision_count,reply_count,created_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4,'open',$5::uuid,1,0,$6,$6)`, id, course, actor, draft.Category, revisionID, at); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO academy.discussion_thread_revisions (id,thread_id,revision_number,title,content,created_at) VALUES ($1::uuid,$2::uuid,1,$3,$4,$5)`, revisionID, id, draft.Title, draft.Content, at); err != nil {
			return err
		}
		if err := insertDiscussionArtifacts(ctx, tx, &revisionID, nil, mediaIDs, mentionIDs, actor, draft.Media, draft.MentionUserIDs, at); err != nil {
			return err
		}
		return enqueueDiscussionEvent(ctx, tx, AcademyDiscussionThreadCreatedEventType, "discussion_thread_created", course, actor, &id, nil, nil, nil, at)
	})
	if err != nil {
		return DiscussionThread{}, mapDiscussionWriteError("create discussion thread", err)
	}
	return store.FindDiscussionThread(ctx, id, actor)
}

func (store *PostgreSQLDiscussionStore) UpdateDiscussionThread(ctx context.Context, id DiscussionThreadID, revisionID DiscussionThreadRevisionID, mediaIDs []DiscussionMediaID, mentionIDs []DiscussionMentionID, actor UserID, draft DiscussionThreadDraft, expected, at time.Time, access DiscussionAccess) (DiscussionThread, error) {
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanDiscussionThread(tx.QueryRow(ctx, `SELECT `+discussionThreadProjection+` FROM academy.discussion_threads thread JOIN academy.discussion_thread_revisions revision ON revision.id=thread.current_revision_id WHERE thread.id=$1::uuid AND thread.updated_at=$2 FOR UPDATE OF thread`, id, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDiscussionConflict
		}
		if err != nil {
			return err
		}
		if current.AuthorUserID != actor || current.Status == DiscussionStatusRemoved || current.RevisionCount >= MaximumDiscussionRevisions {
			return ErrDiscussionConflict
		}
		if err := revalidateDiscussionAccess(ctx, tx, current.CourseID, actor, at, access); err != nil {
			return err
		}
		number := current.RevisionCount + 1
		if _, err := tx.Exec(ctx, `INSERT INTO academy.discussion_thread_revisions (id,thread_id,revision_number,title,content,created_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6)`, revisionID, id, number, draft.Title, draft.Content, at); err != nil {
			return err
		}
		if err := insertDiscussionArtifacts(ctx, tx, &revisionID, nil, mediaIDs, mentionIDs, actor, draft.Media, draft.MentionUserIDs, at); err != nil {
			return err
		}
		command, err := tx.Exec(ctx, `UPDATE academy.discussion_threads SET category=$2,current_revision_id=$3::uuid,revision_count=$4,updated_at=$5 WHERE id=$1::uuid AND updated_at=$6`, id, draft.Category, revisionID, number, at, expected)
		if err != nil {
			return err
		}
		if command.RowsAffected() != 1 {
			return ErrDiscussionConflict
		}
		return enqueueDiscussionEvent(ctx, tx, AcademyDiscussionThreadUpdatedEventType, "discussion_thread_updated", current.CourseID, actor, &id, nil, nil, nil, at)
	})
	if err != nil {
		return DiscussionThread{}, mapDiscussionWriteError("update discussion thread", err)
	}
	return store.FindDiscussionThread(ctx, id, actor)
}

func (store *PostgreSQLDiscussionStore) ResolveDiscussionThread(ctx context.Context, id DiscussionThreadID, actor UserID, expected, at time.Time, access DiscussionAccess) (DiscussionThread, error) {
	return store.mutateThreadStatus(ctx, id, actor, "", expected, at, access, DiscussionStatusResolved)
}
func (store *PostgreSQLDiscussionStore) RemoveDiscussionThread(ctx context.Context, id DiscussionThreadID, actor UserID, reason string, expected, at time.Time, access DiscussionAccess) (DiscussionThread, error) {
	return store.mutateThreadStatus(ctx, id, actor, reason, expected, at, access, DiscussionStatusRemoved)
}
func (store *PostgreSQLDiscussionStore) mutateThreadStatus(ctx context.Context, id DiscussionThreadID, actor UserID, reason string, expected, at time.Time, access DiscussionAccess, status DiscussionStatus) (DiscussionThread, error) {
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanDiscussionThread(tx.QueryRow(ctx, `SELECT `+discussionThreadProjection+` FROM academy.discussion_threads thread JOIN academy.discussion_thread_revisions revision ON revision.id=thread.current_revision_id WHERE thread.id=$1::uuid AND thread.updated_at=$2 FOR UPDATE OF thread`, id, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDiscussionConflict
		}
		if err != nil {
			return err
		}
		if err := revalidateDiscussionAccess(ctx, tx, current.CourseID, actor, at, access); err != nil {
			return err
		}
		if !access.Manager && current.AuthorUserID != actor {
			return ErrDiscussionForbidden
		}
		var command pgconn.CommandTag
		if status == DiscussionStatusResolved {
			command, err = tx.Exec(ctx, `UPDATE academy.discussion_threads SET status='resolved',resolved_by_user_id=$2::uuid,resolved_at=$3,updated_at=$3 WHERE id=$1::uuid AND status='open' AND updated_at=$4`, id, actor, at, expected)
		} else {
			command, err = tx.Exec(ctx, `UPDATE academy.discussion_threads SET status='removed',resolved_by_user_id=NULL,resolved_at=NULL,removed_by_user_id=$2::uuid,removal_reason=$3,removed_at=$4,updated_at=$4 WHERE id=$1::uuid AND status<>'removed' AND updated_at=$5`, id, actor, reason, at, expected)
		}
		if err != nil {
			return err
		}
		if command.RowsAffected() != 1 {
			return ErrDiscussionConflict
		}
		typeName, operation := AcademyDiscussionThreadResolvedEventType, "discussion_thread_resolved"
		if status == DiscussionStatusRemoved {
			typeName, operation = AcademyDiscussionThreadRemovedEventType, "discussion_thread_removed"
		}
		return enqueueDiscussionEvent(ctx, tx, typeName, operation, current.CourseID, actor, &id, nil, nil, nil, at)
	})
	if err != nil {
		return DiscussionThread{}, mapDiscussionWriteError("change discussion thread status", err)
	}
	return store.FindDiscussionThread(ctx, id, actor)
}

func (store *PostgreSQLDiscussionStore) CreateDiscussionReply(ctx context.Context, id DiscussionReplyID, revisionID DiscussionReplyRevisionID, mediaIDs []DiscussionMediaID, mentionIDs []DiscussionMentionID, threadID DiscussionThreadID, actor UserID, draft DiscussionReplyDraft, at time.Time, access DiscussionAccess) (DiscussionReply, error) {
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		thread, err := scanDiscussionThread(tx.QueryRow(ctx, `SELECT `+discussionThreadProjection+` FROM academy.discussion_threads thread JOIN academy.discussion_thread_revisions revision ON revision.id=thread.current_revision_id WHERE thread.id=$1::uuid FOR UPDATE OF thread`, threadID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDiscussionNotFound
		}
		if err != nil {
			return err
		}
		if thread.Status != DiscussionStatusOpen {
			return ErrDiscussionConflict
		}
		if err := revalidateDiscussionAccess(ctx, tx, thread.CourseID, actor, at, access); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO academy.discussion_replies (id,thread_id,course_id,author_user_id,status,current_revision_id,revision_count,created_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,'open',$5::uuid,1,$6,$6)`, id, threadID, thread.CourseID, actor, revisionID, at); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO academy.discussion_reply_revisions (id,reply_id,revision_number,content,created_at) VALUES ($1::uuid,$2::uuid,1,$3,$4)`, revisionID, id, draft.Content, at); err != nil {
			return err
		}
		if err := insertDiscussionArtifacts(ctx, tx, nil, &revisionID, mediaIDs, mentionIDs, actor, draft.Media, draft.MentionUserIDs, at); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE academy.discussion_threads SET reply_count=reply_count+1,updated_at=$2 WHERE id=$1::uuid`, threadID, at); err != nil {
			return err
		}
		return enqueueDiscussionEvent(ctx, tx, AcademyDiscussionReplyCreatedEventType, "discussion_reply_created", thread.CourseID, actor, &threadID, &id, nil, nil, at)
	})
	if err != nil {
		return DiscussionReply{}, mapDiscussionWriteError("create discussion reply", err)
	}
	return store.FindDiscussionReply(ctx, id, actor)
}

func (store *PostgreSQLDiscussionStore) UpdateDiscussionReply(ctx context.Context, id DiscussionReplyID, revisionID DiscussionReplyRevisionID, mediaIDs []DiscussionMediaID, mentionIDs []DiscussionMentionID, actor UserID, draft DiscussionReplyDraft, expected, at time.Time, access DiscussionAccess) (DiscussionReply, error) {
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanDiscussionReply(tx.QueryRow(ctx, `SELECT `+discussionReplyProjection+` FROM academy.discussion_replies reply JOIN academy.discussion_reply_revisions revision ON revision.id=reply.current_revision_id WHERE reply.id=$1::uuid AND reply.updated_at=$2 FOR UPDATE OF reply`, id, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDiscussionConflict
		}
		if err != nil {
			return err
		}
		if current.AuthorUserID != actor || current.Status == DiscussionStatusRemoved || current.RevisionCount >= MaximumDiscussionRevisions {
			return ErrDiscussionConflict
		}
		if err := revalidateDiscussionAccess(ctx, tx, current.CourseID, actor, at, access); err != nil {
			return err
		}
		number := current.RevisionCount + 1
		if _, err := tx.Exec(ctx, `INSERT INTO academy.discussion_reply_revisions (id,reply_id,revision_number,content,created_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5)`, revisionID, id, number, draft.Content, at); err != nil {
			return err
		}
		if err := insertDiscussionArtifacts(ctx, tx, nil, &revisionID, mediaIDs, mentionIDs, actor, draft.Media, draft.MentionUserIDs, at); err != nil {
			return err
		}
		command, err := tx.Exec(ctx, `UPDATE academy.discussion_replies SET current_revision_id=$2::uuid,revision_count=$3,updated_at=$4 WHERE id=$1::uuid AND updated_at=$5`, id, revisionID, number, at, expected)
		if err != nil {
			return err
		}
		if command.RowsAffected() != 1 {
			return ErrDiscussionConflict
		}
		return enqueueDiscussionEvent(ctx, tx, AcademyDiscussionReplyUpdatedEventType, "discussion_reply_updated", current.CourseID, actor, &current.ThreadID, &id, nil, nil, at)
	})
	if err != nil {
		return DiscussionReply{}, mapDiscussionWriteError("update discussion reply", err)
	}
	return store.FindDiscussionReply(ctx, id, actor)
}

func (store *PostgreSQLDiscussionStore) RemoveDiscussionReply(ctx context.Context, id DiscussionReplyID, actor UserID, reason string, expected, at time.Time, access DiscussionAccess) (DiscussionReply, error) {
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		current, err := scanDiscussionReply(tx.QueryRow(ctx, `SELECT `+discussionReplyProjection+` FROM academy.discussion_replies reply JOIN academy.discussion_reply_revisions revision ON revision.id=reply.current_revision_id WHERE reply.id=$1::uuid AND reply.updated_at=$2 FOR UPDATE OF reply`, id, expected))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDiscussionConflict
		}
		if err != nil {
			return err
		}
		if err := revalidateDiscussionAccess(ctx, tx, current.CourseID, actor, at, access); err != nil {
			return err
		}
		if !access.Manager && current.AuthorUserID != actor {
			return ErrDiscussionForbidden
		}
		command, err := tx.Exec(ctx, `UPDATE academy.discussion_replies SET status='removed',removed_by_user_id=$2::uuid,removal_reason=$3,removed_at=$4,updated_at=$4 WHERE id=$1::uuid AND status='open' AND updated_at=$5`, id, actor, reason, at, expected)
		if err != nil {
			return err
		}
		if command.RowsAffected() != 1 {
			return ErrDiscussionConflict
		}
		return enqueueDiscussionEvent(ctx, tx, AcademyDiscussionReplyRemovedEventType, "discussion_reply_removed", current.CourseID, actor, &current.ThreadID, &id, nil, nil, at)
	})
	if err != nil {
		return DiscussionReply{}, mapDiscussionWriteError("remove discussion reply", err)
	}
	return store.FindDiscussionReply(ctx, id, actor)
}

func (store *PostgreSQLDiscussionStore) SetDiscussionReaction(ctx context.Context, proposed DiscussionReactionID, entityType DiscussionEntityType, entityID string, actor UserID, reactionType DiscussionReactionType, at time.Time, access DiscussionAccess) (DiscussionReaction, bool, error) {
	var reaction DiscussionReaction
	changed := false
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		course, thread, reply, err := lockDiscussionEntity(ctx, tx, entityType, entityID)
		if err != nil {
			return err
		}
		if err := revalidateDiscussionAccess(ctx, tx, course, actor, at, access); err != nil {
			return err
		}
		reaction, err = scanDiscussionReaction(tx.QueryRow(ctx, `SELECT id::text,entity_type,entity_id::text,course_id::text,user_id::text,reaction_type,active,created_at,updated_at,removed_at FROM academy.discussion_reactions WHERE entity_type=$1 AND entity_id=$2::uuid AND user_id=$3::uuid AND reaction_type=$4 FOR UPDATE`, entityType, entityID, actor, reactionType))
		if errors.Is(err, pgx.ErrNoRows) {
			reaction = DiscussionReaction{ID: proposed, EntityType: entityType, EntityID: entityID, CourseID: course, UserID: actor, ReactionType: reactionType, Active: true, CreatedAt: at, UpdatedAt: at}
			_, err = tx.Exec(ctx, `INSERT INTO academy.discussion_reactions (id,entity_type,entity_id,course_id,user_id,reaction_type,active,created_at,updated_at) VALUES ($1::uuid,$2,$3::uuid,$4::uuid,$5::uuid,$6,true,$7,$7)`, proposed, entityType, entityID, course, actor, reactionType, at)
			changed = err == nil
		} else if err == nil && !reaction.Active {
			_, err = tx.Exec(ctx, `UPDATE academy.discussion_reactions SET active=true,removed_at=NULL,updated_at=$2 WHERE id=$1::uuid`, reaction.ID, at)
			reaction.Active = true
			reaction.RemovedAt = nil
			reaction.UpdatedAt = at
			changed = err == nil
		}
		if err != nil {
			return err
		}
		if !changed {
			return nil
		}
		return enqueueDiscussionEvent(ctx, tx, AcademyDiscussionReactionSetEventType, "discussion_reaction_set", course, actor, thread, reply, &reaction.ID, nil, at)
	})
	if err != nil {
		return DiscussionReaction{}, false, mapDiscussionWriteError("set discussion reaction", err)
	}
	return reaction, changed, nil
}

func (store *PostgreSQLDiscussionStore) RemoveDiscussionReaction(ctx context.Context, entityType DiscussionEntityType, entityID string, actor UserID, reactionType DiscussionReactionType, at time.Time, access DiscussionAccess) (DiscussionReaction, bool, error) {
	var reaction DiscussionReaction
	changed := false
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		course, thread, reply, err := lockDiscussionEntity(ctx, tx, entityType, entityID)
		if err != nil {
			return err
		}
		if err := revalidateDiscussionAccess(ctx, tx, course, actor, at, access); err != nil {
			return err
		}
		reaction, err = scanDiscussionReaction(tx.QueryRow(ctx, `SELECT id::text,entity_type,entity_id::text,course_id::text,user_id::text,reaction_type,active,created_at,updated_at,removed_at FROM academy.discussion_reactions WHERE entity_type=$1 AND entity_id=$2::uuid AND user_id=$3::uuid AND reaction_type=$4 FOR UPDATE`, entityType, entityID, actor, reactionType))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !reaction.Active {
			return nil
		}
		if _, err = tx.Exec(ctx, `UPDATE academy.discussion_reactions SET active=false,removed_at=$2,updated_at=$2 WHERE id=$1::uuid`, reaction.ID, at); err != nil {
			return err
		}
		reaction.Active = false
		reaction.RemovedAt = &at
		reaction.UpdatedAt = at
		changed = true
		return enqueueDiscussionEvent(ctx, tx, AcademyDiscussionReactionRemovedEventType, "discussion_reaction_removed", course, actor, thread, reply, &reaction.ID, nil, at)
	})
	if err != nil {
		return DiscussionReaction{}, false, mapDiscussionWriteError("remove discussion reaction", err)
	}
	return reaction, changed, nil
}

func (store *PostgreSQLDiscussionStore) EndorseDiscussionReply(ctx context.Context, id DiscussionEndorsementID, replyID DiscussionReplyID, actor UserID, at time.Time, access DiscussionAccess) (DiscussionEndorsement, error) {
	var value DiscussionEndorsement
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		reply, err := scanDiscussionReply(tx.QueryRow(ctx, `SELECT `+discussionReplyProjection+` FROM academy.discussion_replies reply JOIN academy.discussion_reply_revisions revision ON revision.id=reply.current_revision_id WHERE reply.id=$1::uuid FOR UPDATE OF reply`, replyID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDiscussionNotFound
		}
		if err != nil {
			return err
		}
		if reply.Status == DiscussionStatusRemoved {
			return ErrDiscussionConflict
		}
		if err := revalidateDiscussionAccess(ctx, tx, reply.CourseID, actor, at, access); err != nil {
			return err
		}
		value = DiscussionEndorsement{ID: id, ReplyID: replyID, CourseID: reply.CourseID, EndorsedByUserID: actor, EndorsedAt: at}
		if _, err = tx.Exec(ctx, `INSERT INTO academy.discussion_reply_endorsements (id,reply_id,course_id,endorsed_by_user_id,endorsed_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5)`, id, replyID, reply.CourseID, actor, at); err != nil {
			return err
		}
		return enqueueDiscussionEvent(ctx, tx, AcademyDiscussionReplyEndorsedEventType, "discussion_reply_endorsed", reply.CourseID, actor, &reply.ThreadID, &replyID, nil, &id, at)
	})
	if err != nil {
		return DiscussionEndorsement{}, mapDiscussionWriteError("endorse discussion reply", err)
	}
	return value, nil
}

func insertDiscussionArtifacts(ctx context.Context, tx database.Transaction, threadRevision *DiscussionThreadRevisionID, replyRevision *DiscussionReplyRevisionID, mediaIDs []DiscussionMediaID, mentionIDs []DiscussionMentionID, actor UserID, media []DiscussionMediaInput, mentions []UserID, at time.Time) error {
	for index, item := range media {
		if _, err := tx.Exec(ctx, `INSERT INTO academy.discussion_media (id,thread_revision_id,reply_revision_id,position,owner_user_id,object_key,filename,content_type,size_bytes,sha256,created_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4,$5::uuid,$6,$7,$8,$9,$10,$11)`, mediaIDs[index], nullableDiscussionThreadRevision(threadRevision), nullableDiscussionReplyRevision(replyRevision), index+1, actor, item.ObjectKey, item.Filename, item.ContentType, item.SizeBytes, item.SHA256, at); err != nil {
			return err
		}
	}
	for index, target := range mentions {
		if _, err := tx.Exec(ctx, `INSERT INTO academy.discussion_mentions (id,thread_revision_id,reply_revision_id,target_user_id,mentioned_by_user_id,created_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6)`, mentionIDs[index], nullableDiscussionThreadRevision(threadRevision), nullableDiscussionReplyRevision(replyRevision), target, actor, at); err != nil {
			return err
		}
	}
	return nil
}

func loadThreadArtifacts(ctx context.Context, db database.DBTX, value *DiscussionThread, viewer UserID) error {
	media, mentions, err := loadDiscussionArtifacts(ctx, db, &value.CurrentRevision.ID, nil)
	if err != nil {
		return err
	}
	value.CurrentRevision.Media = media
	value.CurrentRevision.Mentions = mentions
	counts, mine, err := loadDiscussionReactions(ctx, db, DiscussionEntityThread, string(value.ID), viewer)
	value.ReactionCounts = counts
	value.ViewerReactions = mine
	return err
}
func loadReplyArtifacts(ctx context.Context, db database.DBTX, value *DiscussionReply, viewer UserID) error {
	media, mentions, err := loadDiscussionArtifacts(ctx, db, nil, &value.CurrentRevision.ID)
	if err != nil {
		return err
	}
	value.CurrentRevision.Media = media
	value.CurrentRevision.Mentions = mentions
	counts, mine, err := loadDiscussionReactions(ctx, db, DiscussionEntityReply, string(value.ID), viewer)
	if err != nil {
		return err
	}
	value.ReactionCounts = counts
	value.ViewerReactions = mine
	var endorsement DiscussionEndorsement
	var id, rid, course, actor string
	err = db.QueryRow(ctx, `SELECT id::text,reply_id::text,course_id::text,endorsed_by_user_id::text,endorsed_at FROM academy.discussion_reply_endorsements WHERE reply_id=$1::uuid`, value.ID).Scan(&id, &rid, &course, &actor, &endorsement.EndorsedAt)
	if err == nil {
		endorsement.ID = DiscussionEndorsementID(id)
		endorsement.ReplyID = DiscussionReplyID(rid)
		endorsement.CourseID = CourseID(course)
		endorsement.EndorsedByUserID = UserID(actor)
		value.Endorsement = &endorsement
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return nil
}
func loadDiscussionArtifacts(ctx context.Context, db database.DBTX, threadRevision *DiscussionThreadRevisionID, replyRevision *DiscussionReplyRevisionID) ([]DiscussionMedia, []DiscussionMention, error) {
	mediaRows, err := db.Query(ctx, `SELECT id::text,thread_revision_id::text,reply_revision_id::text,position,owner_user_id::text,object_key,filename,content_type,size_bytes,sha256,created_at FROM academy.discussion_media WHERE thread_revision_id IS NOT DISTINCT FROM $1::uuid AND reply_revision_id IS NOT DISTINCT FROM $2::uuid ORDER BY position`, nullableDiscussionThreadRevision(threadRevision), nullableDiscussionReplyRevision(replyRevision))
	if err != nil {
		return nil, nil, err
	}
	defer mediaRows.Close()
	media := []DiscussionMedia{}
	for mediaRows.Next() {
		var item DiscussionMedia
		var id, owner string
		var trid, rid *string
		if err := mediaRows.Scan(&id, &trid, &rid, &item.Position, &owner, &item.ObjectKey, &item.Filename, &item.ContentType, &item.SizeBytes, &item.SHA256, &item.CreatedAt); err != nil {
			return nil, nil, err
		}
		item.ID = DiscussionMediaID(id)
		item.OwnerUserID = UserID(owner)
		if trid != nil {
			x := DiscussionThreadRevisionID(*trid)
			item.ThreadRevisionID = &x
		}
		if rid != nil {
			x := DiscussionReplyRevisionID(*rid)
			item.ReplyRevisionID = &x
		}
		media = append(media, item)
	}
	mentionRows, err := db.Query(ctx, `SELECT id::text,thread_revision_id::text,reply_revision_id::text,target_user_id::text,mentioned_by_user_id::text,created_at FROM academy.discussion_mentions WHERE thread_revision_id IS NOT DISTINCT FROM $1::uuid AND reply_revision_id IS NOT DISTINCT FROM $2::uuid ORDER BY created_at,id`, nullableDiscussionThreadRevision(threadRevision), nullableDiscussionReplyRevision(replyRevision))
	if err != nil {
		return nil, nil, err
	}
	defer mentionRows.Close()
	mentions := []DiscussionMention{}
	for mentionRows.Next() {
		var item DiscussionMention
		var id, target, actor string
		var trid, rid *string
		if err := mentionRows.Scan(&id, &trid, &rid, &target, &actor, &item.CreatedAt); err != nil {
			return nil, nil, err
		}
		item.ID = DiscussionMentionID(id)
		item.TargetUserID = UserID(target)
		item.MentionedByUserID = UserID(actor)
		if trid != nil {
			x := DiscussionThreadRevisionID(*trid)
			item.ThreadRevisionID = &x
		}
		if rid != nil {
			x := DiscussionReplyRevisionID(*rid)
			item.ReplyRevisionID = &x
		}
		mentions = append(mentions, item)
	}
	return media, mentions, mentionRows.Err()
}
func loadDiscussionReactions(ctx context.Context, db database.DBTX, entity DiscussionEntityType, id string, viewer UserID) (map[DiscussionReactionType]int, []DiscussionReactionType, error) {
	rows, err := db.Query(ctx, `SELECT reaction_type,COUNT(*),BOOL_OR(user_id=$3::uuid) FROM academy.discussion_reactions WHERE entity_type=$1 AND entity_id=$2::uuid AND active GROUP BY reaction_type ORDER BY reaction_type`, entity, id, viewer)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	counts := map[DiscussionReactionType]int{}
	mine := []DiscussionReactionType{}
	for rows.Next() {
		var kind DiscussionReactionType
		var count int
		var selected bool
		if err := rows.Scan(&kind, &count, &selected); err != nil {
			return nil, nil, err
		}
		counts[kind] = count
		if selected {
			mine = append(mine, kind)
		}
	}
	return counts, mine, rows.Err()
}

type discussionScanner interface{ Scan(...any) error }

func scanDiscussionThread(row discussionScanner) (DiscussionThread, error) {
	var value DiscussionThread
	var id, course, author, category, status, current, revisionID string
	var resolvedBy, removedBy *string
	if err := row.Scan(&id, &course, &author, &category, &status, &current, &value.RevisionCount, &value.ReplyCount, &value.CreatedAt, &value.UpdatedAt, &resolvedBy, &value.ResolvedAt, &removedBy, &value.RemovalReason, &value.RemovedAt, &revisionID, &value.CurrentRevision.RevisionNumber, &value.CurrentRevision.Title, &value.CurrentRevision.Content, &value.CurrentRevision.CreatedAt); err != nil {
		return DiscussionThread{}, err
	}
	value.ID = DiscussionThreadID(id)
	value.CourseID = CourseID(course)
	value.AuthorUserID = UserID(author)
	value.Category = DiscussionCategory(category)
	value.Status = DiscussionStatus(status)
	value.CurrentRevisionID = DiscussionThreadRevisionID(current)
	value.CurrentRevision.ID = DiscussionThreadRevisionID(revisionID)
	value.CurrentRevision.ThreadID = value.ID
	if resolvedBy != nil {
		x := UserID(*resolvedBy)
		value.ResolvedByUserID = &x
	}
	if removedBy != nil {
		x := UserID(*removedBy)
		value.RemovedByUserID = &x
	}
	return value, nil
}
func scanDiscussionReply(row discussionScanner) (DiscussionReply, error) {
	var value DiscussionReply
	var id, thread, course, author, status, current, revisionID string
	var removedBy *string
	if err := row.Scan(&id, &thread, &course, &author, &status, &current, &value.RevisionCount, &value.CreatedAt, &value.UpdatedAt, &removedBy, &value.RemovalReason, &value.RemovedAt, &revisionID, &value.CurrentRevision.RevisionNumber, &value.CurrentRevision.Content, &value.CurrentRevision.CreatedAt); err != nil {
		return DiscussionReply{}, err
	}
	value.ID = DiscussionReplyID(id)
	value.ThreadID = DiscussionThreadID(thread)
	value.CourseID = CourseID(course)
	value.AuthorUserID = UserID(author)
	value.Status = DiscussionStatus(status)
	value.CurrentRevisionID = DiscussionReplyRevisionID(current)
	value.CurrentRevision.ID = DiscussionReplyRevisionID(revisionID)
	value.CurrentRevision.ReplyID = value.ID
	if removedBy != nil {
		x := UserID(*removedBy)
		value.RemovedByUserID = &x
	}
	return value, nil
}
func scanDiscussionReaction(row discussionScanner) (DiscussionReaction, error) {
	var value DiscussionReaction
	var id, entity, entityID, course, user, kind string
	if err := row.Scan(&id, &entity, &entityID, &course, &user, &kind, &value.Active, &value.CreatedAt, &value.UpdatedAt, &value.RemovedAt); err != nil {
		return DiscussionReaction{}, err
	}
	value.ID = DiscussionReactionID(id)
	value.EntityType = DiscussionEntityType(entity)
	value.EntityID = entityID
	value.CourseID = CourseID(course)
	value.UserID = UserID(user)
	value.ReactionType = DiscussionReactionType(kind)
	return value, nil
}

func lockDiscussionEntity(ctx context.Context, tx database.Transaction, entity DiscussionEntityType, id string) (CourseID, *DiscussionThreadID, *DiscussionReplyID, error) {
	var course string
	if entity == DiscussionEntityThread {
		var status string
		if err := tx.QueryRow(ctx, `SELECT course_id::text,status FROM academy.discussion_threads WHERE id=$1::uuid FOR SHARE`, id).Scan(&course, &status); errors.Is(err, pgx.ErrNoRows) {
			return "", nil, nil, ErrDiscussionNotFound
		} else if err != nil {
			return "", nil, nil, err
		} else if status == string(DiscussionStatusRemoved) {
			return "", nil, nil, ErrDiscussionConflict
		}
		thread := DiscussionThreadID(id)
		return CourseID(course), &thread, nil, nil
	}
	var status string
	if err := tx.QueryRow(ctx, `SELECT course_id::text,status FROM academy.discussion_replies WHERE id=$1::uuid FOR SHARE`, id).Scan(&course, &status); errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil, ErrDiscussionNotFound
	} else if err != nil {
		return "", nil, nil, err
	} else if status == string(DiscussionStatusRemoved) {
		return "", nil, nil, ErrDiscussionConflict
	}
	reply := DiscussionReplyID(id)
	return CourseID(course), nil, &reply, nil
}

func revalidateDiscussionAccess(ctx context.Context, tx database.Transaction, course CourseID, actor UserID, at time.Time, access DiscussionAccess) error {
	if access.Manager {
		if !access.RequireAssignment {
			return nil
		}
		active, err := hasActiveInstructorAssignment(ctx, tx, course, actor, at)
		if err != nil {
			return err
		}
		if !active {
			return ErrDiscussionForbidden
		}
		return nil
	}
	if access.EnrollmentID == nil {
		return ErrDiscussionForbidden
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.enrollments WHERE id=$1::uuid AND course_id=$2::uuid AND user_id=$3::uuid AND status='active' AND payment_lock_id IS NULL AND activated_at IS NOT NULL AND activated_at<=$4)`, *access.EnrollmentID, course, actor, at).Scan(&active); err != nil {
		return err
	}
	if !active {
		return ErrDiscussionForbidden
	}
	return nil
}
func enqueueDiscussionEvent(ctx context.Context, tx database.Transaction, eventType, operation string, course CourseID, actor UserID, thread *DiscussionThreadID, reply *DiscussionReplyID, reaction *DiscussionReactionID, endorsement *DiscussionEndorsementID, at time.Time) error {
	payload := administrationEventPayload{Operation: operation, ActorID: actor, CourseID: &course, DiscussionThreadID: thread, DiscussionReplyID: reply, DiscussionReactionID: reaction, DiscussionEndorsementID: endorsement}
	subject := string(course)
	if thread != nil {
		subject = string(*thread)
	}
	return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{Type: eventType, Subject: subject, OccurredAt: at, Payload: payload})
}
func nullableDiscussionThreadRevision(value *DiscussionThreadRevisionID) any {
	if value == nil {
		return nil
	}
	return *value
}
func nullableDiscussionReplyRevision(value *DiscussionReplyRevisionID) any {
	if value == nil {
		return nil
	}
	return *value
}
func mapDiscussionWriteError(operation string, err error) error {
	if errors.Is(err, ErrDiscussionNotFound) || errors.Is(err, ErrDiscussionForbidden) || errors.Is(err, ErrDiscussionConflict) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "23503" || pgErr.Code == "23505" || pgErr.Code == "23514" || pgErr.Code == "P0001" {
			return fmt.Errorf("%s: %w", operation, ErrDiscussionConflict)
		}
		return sanitizedAcademyPostgreSQLError(operation, pgErr)
	}
	return fmt.Errorf("%s: %w", operation, err)
}
