package models

import "time"

// High availability of a guest (ADR 0014 A8, B9, amendment 13).

// States of the agent's HA flag. Both protect the guest alike.
const (
	// HAFlagPending: written before the cluster's state gets HA.
	HAFlagPending = "pending"
	// HAFlagOn: a confirmed state showed HA on.
	HAFlagOn = "on"
)

// HAFlag is the agent's own mark of an HA guest: it is started here only
// while this node holds a lease and owns the guest.
type HAFlag struct {
	GuestID   string    `json:"guest_id"`
	Kind      string    `json:"kind"`
	ClusterID string    `json:"cluster_id"`
	State     string    `json:"state"`
	OpID      string    `json:"op_id"`
	Since     time.Time `json:"since"`
}

// GuestElsewhere is the agent's finding that the cluster gives a guest that
// is here to another node.
type GuestElsewhere struct {
	GuestID   string    `json:"guest_id"`
	Kind      string    `json:"kind"`
	Owner     string    `json:"owner"`
	ClusterID string    `json:"cluster_id"`
	Since     time.Time `json:"since"`
}

// AgentHA is what the agent holds of HA: both tables, and whether it
// accepts HA without a watchdog.
type AgentHA struct {
	Flags     []HAFlag         `json:"flags"`
	Elsewhere []GuestElsewhere `json:"elsewhere"`
	// AllowWithoutWatchdog is ha.allow_without_watchdog.
	AllowWithoutWatchdog bool `json:"allow_without_watchdog"`
}

// Flag returns a guest's flag, or nil.
func (a AgentHA) Flag(guestID string) *HAFlag {
	for i := range a.Flags {
		if a.Flags[i].GuestID == guestID {
			return &a.Flags[i]
		}
	}
	return nil
}

// HATask is the payload of guest.ha.set and guest.ha.clear.
type HATask struct {
	Kind    string `json:"kind"`
	GuestID string `json:"guest_id"`
	// Form is HAFormPending or HAFormOff (guest.ha.set).
	Form string `json:"form,omitempty"`
	// OpID is the operation ID of the guest.ha entry that follows
	// (HAFormPending).
	OpID string `json:"op_id,omitempty"`
}

// Forms of guest.ha.set. There is none for "on": the agent does that itself
// when the cluster's confirmed state shows HA on.
const (
	HAFormPending = "pending"
	HAFormOff     = "off"
)

// Task types of the agent's flag.
const (
	TaskGuestHASet   = "guest.ha.set"
	TaskGuestHAClear = "guest.ha.clear"
)

// Error codes of HA.
const (
	// CodeHARefused: HA cannot be turned on, or a flag cleared, now (409);
	// details.reason says why.
	CodeHARefused = "ha_refused"
	// CodeHAOn: not possible while HA is on for the guest (409).
	CodeHAOn = "ha_on"
	// CodeHANoLease: an HA guest starts only while its node holds a lease
	// (503). It passes by itself.
	CodeHANoLease = "ha_no_lease"
	// CodeHANotOwner: the cluster's state does not show this node as the
	// owner of an HA guest (409).
	CodeHANotOwner = "ha_not_owner"
	// CodeGuestElsewhere: the cluster gave the guest to another node (409).
	CodeGuestElsewhere = "guest_elsewhere"
)

// Reasons of ha_refused, and of a guest that is not protected.
const (
	ReasonNoLease       = "no_lease"
	ReasonNoWatchdog    = "no_watchdog"
	ReasonVoters        = "voters"
	ReasonNoReplication = "no_replication"
	ReasonReplicaState  = "replica_not_ready"
	ReasonBridges       = "missing_bridges"
	ReasonTargetMember  = "target_not_member"
	ReasonHAOwned       = "owned_with_ha_on"
)

// The agent's health checks of HA; none is critical.
const (
	CheckHAWatchdog     = "ha_watchdog"
	CheckGuestElsewhere = "guest_elsewhere"
	CheckHAFlag         = "ha_flag"
)

// HARefused is an ha_refused refusal (409).
func HARefused(reason, msg string, details map[string]any) *Error {
	d := map[string]any{"reason": reason}
	for k, v := range details {
		d[k] = v
	}
	return &Error{Code: CodeHARefused, Message: msg, Details: d}
}

// HAOn refuses something that is not possible while HA is on.
func HAOn(guestID, what string) *Error {
	return &Error{Code: CodeHAOn, Message: "HA is on for the guest: turn HA off before " + what, Details: map[string]any{"guest_id": guestID}}
}

// HAView is GET …/ha, and PUT's answer with its outcome.
type HAView struct {
	GuestID string `json:"guest_id"`
	// On is the cluster's setting.
	On bool `json:"on"`
	// Protected: HA is on and nothing is missing for another node to take
	// the guest over; NotProtected says what is missing.
	Protected    bool            `json:"protected"`
	NotProtected []HAUnprotected `json:"not_protected"`
	// Host is the mark this node's agent holds for the guest, null without
	// one or when the agent did not say (HostError).
	Host      *HAHostMark `json:"host"`
	HostError *ErrorBody  `json:"host_error,omitempty"`
	// Outcome is PUT's: applied or unchanged. MarkLeft is PUT off's when
	// the setting is written and the host's mark is still there: it is
	// removed later.
	Outcome  string     `json:"outcome,omitempty"`
	MarkLeft *ErrorBody `json:"mark_left,omitempty"`
}

// HAUnprotected is one reason why an HA guest is not protected.
type HAUnprotected struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// HAHostMark is the agent's HA flag of a guest: pending or on.
type HAHostMark struct {
	State string    `json:"state"`
	Since time.Time `json:"since"`
}

// HASetRequest is PUT …/ha's body.
type HASetRequest struct {
	On *bool `json:"on"`
}
