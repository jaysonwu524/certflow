package store

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/regenbio/certflow/apps/control-plane/internal/id"
)

type Agent struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Host       string      `json:"host"`
	Port       int         `json:"port"`
	Generation int64       `json:"generation"`
	Status     string      `json:"status"`
	Expires    time.Time   `json:"expires"`
	Seen       *time.Time  `json:"seen"`
	Observed   string      `json:"observed"`
	Check      *AgentCheck `json:"check"`
}

type AgentCheck struct {
	ID       string     `json:"id"`
	State    string     `json:"state"`
	Version  string     `json:"version"`
	Current  bool       `json:"current"`
	Expected string     `json:"expected"`
	Observed string     `json:"observed"`
	Created  time.Time  `json:"created"`
	Finished *time.Time `json:"finished"`
}

// Keep offline status reads, lease assignment and result acceptance in sync.
const currentAgentVersion = `EXISTS (
 SELECT FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id AND v.certificate_id=c.id
 WHERE v.id=q.version_id AND c.deleted_at IS NULL AND c.status IN ('issued','expiring','renewing')
 AND v.revoked_at IS NULL AND now() BETWEEN v.not_before AND v.not_after AND lower(v.sha256_fingerprint)=q.expected)`

func (s *Store) Agents(ctx context.Context) ([]Agent, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id,a.name,a.host,a.port,a.generation,
 CASE WHEN disabled THEN 'disabled'
 WHEN public_key IS NULL THEN CASE WHEN expires_at>now() THEN 'pending' ELSE 'expired' END
 WHEN seen_at>now()-interval '90 seconds' THEN 'online' ELSE 'offline' END,
 expires_at,seen_at,a.observed,
 (SELECT jsonb_build_object('id',q.id,'version',q.version_id,'expected',q.expected,'observed',q.observed,
 'created',q.created_at,'finished',q.finished_at,'current',q.is_current,'state',
 CASE WHEN q.finished_at IS NULL AND (q.deadline<=now() OR NOT q.is_current) THEN 'expired'
 WHEN q.state='leased' AND q.lease_until<=now() THEN 'queued' ELSE q.state END)
 FROM (SELECT q.*,`+currentAgentVersion+` AS is_current
 FROM agent_checks q WHERE q.agent_id=a.id ORDER BY q.created_at DESC LIMIT 1) q)
 FROM site_agents a WHERE owner_id=$1 ORDER BY disabled,name,id`, actorID(ctx))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Agent])
}

func (s *Store) InviteAgent(ctx context.Context, name, host string, port int, grant string) (string, time.Time, error) {
	hash := sha256.Sum256([]byte(grant))
	var agent string
	var expires time.Time
	err := s.pool.QueryRow(ctx, `INSERT INTO site_agents(owner_id,name,host,port,grant_hash)
 VALUES($1,$2,$3,$4,$5) RETURNING id,expires_at`, actorID(ctx), name, host, port, hash[:]).Scan(&agent, &expires)
	return agent, expires, err
}

// Serialize owner and device actions on the same row, including lease
// reassignment, cancellation and key rotation. No network I/O under lock.
func (s *Store) ManageAgent(ctx context.Context, agent, action, request, certificate, check string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var host string
		var enrolled bool
		err := tx.QueryRow(ctx, `SELECT host,public_key IS NOT NULL FROM site_agents
 WHERE id=$1 AND owner_id=$2 AND NOT disabled FOR UPDATE`, agent, actorID(ctx)).Scan(&host, &enrolled)
		if err != nil {
			return err
		}
		switch action {
		case "disable":
			if _, err = tx.Exec(ctx, `UPDATE site_agents SET disabled=true,grant_hash=NULL,public_key=NULL WHERE id=$1`, agent); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE agent_checks SET state='cancelled',finished_at=now() WHERE agent_id=$1 AND finished_at IS NULL`, agent)
			return err
		case "cancel":
			tag, err := tx.Exec(ctx, `UPDATE agent_checks SET state='cancelled',finished_at=now()
 WHERE agent_id=$1 AND id=$2 AND finished_at IS NULL AND deadline>now()`, agent, check)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return ErrRecheck
			}
			return nil
		case "check":
			if !enrolled {
				return ErrRecheck
			}
			var same bool
			err = tx.QueryRow(ctx, `SELECT v.certificate_id=$3 FROM agent_checks q JOIN certificate_versions v ON v.id=q.version_id
 WHERE q.agent_id=$1 AND q.request_id=$2`, agent, request, certificate).Scan(&same)
			if err == nil {
				if same {
					return nil
				}
				return ErrRecheck
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if _, err = expireChecks(ctx, tx, agent); err != nil {
				return err
			}
			var version, fp string
			var names []string
			err = tx.QueryRow(ctx, `SELECT v.id,lower(v.sha256_fingerprint),ARRAY(SELECT domain FROM certificate_domains WHERE certificate_id=c.id)
 FROM certificates c JOIN certificate_versions v ON v.id=c.current_certificate_version_id AND v.certificate_id=c.id
 WHERE c.id=$1 AND c.owner_user_id=$2 AND c.deleted_at IS NULL AND c.status IN ('issued','expiring','renewing')
 AND v.revoked_at IS NULL AND now() BETWEEN v.not_before AND v.not_after AND v.sha256_fingerprint ~ '^[0-9A-Fa-f]{64}$'`, certificate, actorID(ctx)).Scan(&version, &fp, &names)
			if err != nil {
				return err
			}
			if !CoversSite(names, host) {
				return ErrRecheck
			}
			tag, err := tx.Exec(ctx, `INSERT INTO agent_checks(agent_id,request_id,version_id,expected) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, agent, request, version, fp)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return ErrRecheck
			}
			return nil
		}
		return ErrRecheck
	})
}

func expireChecks(ctx context.Context, tx pgx.Tx, agent string) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE agent_checks q SET state='expired',finished_at=now()
 WHERE agent_id=$1 AND finished_at IS NULL AND (deadline<=now() OR NOT `+currentAgentVersion+`)`, agent)
	return tag.RowsAffected() != 0, err
}

type AgentMessage struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Capability string `json:"capability"`
	Stamp      int64  `json:"stamp"`
	Key        []byte `json:"key"`
	Next       []byte `json:"next,omitempty"`
	Grant      string `json:"grant,omitempty"`
	Observed   string `json:"observed,omitempty"`
	Check      string `json:"check,omitempty"`
	Lease      string `json:"lease,omitempty"`
}

type AgentReply struct {
	Generation int64  `json:"generation"`
	Check      string `json:"check,omitempty"`
	Lease      string `json:"lease,omitempty"`
}

// The HTTP boundary verifies the signature over the original bytes. Compare
// the signer with the locked identity to reject revoked or superseded keys.
func (s *Store) ExchangeAgent(ctx context.Context, m AgentMessage) (AgentReply, error) {
	var reply AgentReply
	var expiredResult bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var key, hash []byte
		var valid bool
		err := tx.QueryRow(ctx, `SELECT a.public_key,a.grant_hash,a.expires_at>now(),a.generation
 FROM site_agents a JOIN users u ON u.id=a.owner_id
 WHERE a.id=$1 AND a.host=$2 AND a.port=$3 AND NOT a.disabled AND u.status='active' AND u.deleted_at IS NULL
 AND a.last_stamp<$4 FOR UPDATE OF a`, m.ID, m.Host, m.Port, m.Stamp).Scan(&key, &hash, &valid, &reply.Generation)
		if err != nil {
			return err
		}
		if m.Action == "register" {
			digest := sha256.Sum256([]byte(m.Grant))
			if !valid || key != nil || subtle.ConstantTimeCompare(hash, digest[:]) != 1 {
				return ErrRecheck
			}
			key = m.Key
			reply.Generation++
		} else if !ed25519.PublicKey(key).Equal(ed25519.PublicKey(m.Key)) {
			return ErrRecheck
		}
		if m.Action == "rotate" {
			key = m.Next
			reply.Generation++
		}
		expired, err := expireChecks(ctx, tx, m.ID)
		if err != nil {
			return err
		}
		if expired && m.Action == "result" {
			// Commit expiration without recording the rejected observation.
			expiredResult = true
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE site_agents SET public_key=$2,generation=$3,grant_hash=NULL,last_stamp=$4,
 seen_at=now(),observed=$5 WHERE id=$1`, m.ID, key, reply.Generation, m.Stamp, m.Observed)
		if err != nil {
			return err
		}
		switch m.Action {
		case "poll":
			reply.Lease = id.New()
			err = tx.QueryRow(ctx, `UPDATE agent_checks q SET lease_id=$2,lease_until=now()+interval '45 seconds',state='leased'
 WHERE agent_id=$1 AND (state='queued' OR (state='leased' AND lease_until<=now())) AND deadline>now()
 AND `+currentAgentVersion+`
 RETURNING id`, m.ID, reply.Lease).Scan(&reply.Check)
			if errors.Is(err, pgx.ErrNoRows) {
				reply.Lease = ""
				return nil
			}
			return err
		case "result":
			tag, err := tx.Exec(ctx, `UPDATE agent_checks q SET observed=$4,finished_at=now(),
 state=CASE WHEN $4='' THEN 'unavailable' WHEN expected=$4 THEN 'verified' ELSE 'mismatch' END
 WHERE agent_id=$1 AND id=$2 AND lease_id=$3 AND state='leased' AND lease_until>now() AND deadline>now()
 AND `+currentAgentVersion, m.ID, m.Check, m.Lease, m.Observed)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return ErrRecheck
			}
		}
		return nil
	})
	if err == nil && expiredResult {
		return AgentReply{}, ErrRecheck
	}
	return reply, err
}
