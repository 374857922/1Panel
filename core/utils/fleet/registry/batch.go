package registry

import (
	"context"
	"errors"
)

const MaxBatchNodes = 50

type BatchRequest struct {
	IDs []string `json:"ids"`
	Action string `json:"action"`
	Group *string `json:"group,omitempty"`
}

type BatchResult struct {
	ID string `json:"id"`
	State string `json:"state"`
	Code string `json:"code,omitempty"`
}

// BatchNodes validates the entire selection before any mutation. Each node
// commits independently with its existing audit event; no remote commands are
// executed. The client must reconcile unknown outcomes before retrying.
func (m *Management) BatchNodes(ctx context.Context, actor string, req BatchRequest) ([]BatchResult, error) {
	if !validActor(actor) || len(req.IDs) == 0 || len(req.IDs) > MaxBatchNodes {
		return nil, ErrInvalidInput
	}
	switch req.Action {
	case "enable", "disable", "revoke":
		if req.Group != nil { return nil, ErrInvalidInput }
	case "group":
		if req.Group == nil || !validText(*req.Group, 64) { return nil, ErrInvalidInput }
	default:
		return nil, ErrInvalidInput
	}
	seen := make(map[string]bool, len(req.IDs))
	for _, id := range req.IDs {
		if !validID(id) || seen[id] { return nil, ErrInvalidInput }
		seen[id] = true
	}
	out := make([]BatchResult, 0, len(req.IDs))
	for _, id := range req.IDs {
		item := BatchResult{ID: id, State: "confirmed"}
		if ctx.Err() != nil {
			item.State, item.Code = "not_attempted", "FLEET_CANCELLED"
			out = append(out, item)
			continue
		}
		var err error
		switch req.Action {
		case "enable", "disable":
			err = m.SetEnabled(ctx, actor, id, req.Action == "enable")
		case "revoke":
			err = m.Revoke(ctx, actor, id)
		case "group":
			// Update only group; never overwrite a concurrent display name
			// or remark edit using a stale metadata snapshot.
			_, err = mutate(m, ctx, actor, "node.group", func(s *Store) (bool, string, error) {
				e := transition(s.db.WithContext(ctx).Model(&Node{}).
					Where("id = ? AND state IN ?", id, []string{Pending, Approved, Disabled}).
					Updates(map[string]any{"node_group": *req.Group, "updated_at": s.now().UTC()}))
				return true, id, e
			})
		}
		switch {
		case err == nil:
		case errors.Is(err, ErrStateConflict):
			item.State, item.Code = "rejected", "FLEET_STATE_CONFLICT"
		case errors.Is(err, ErrNotFound):
			item.State, item.Code = "rejected", "FLEET_NOT_FOUND"
		default:
			item.State, item.Code = "unknown", "FLEET_INTERNAL_ERROR"
		}
		out = append(out, item)
	}
	return out, nil
}
