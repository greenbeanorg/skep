package haapi

// PathLease is the lease operation (ADR 0014 B1, amendment 12): this
// node's lease, for the root agent.
const PathLease = "/cluster/v1/lease"

// Lease is the answer of the lease operation. It is made from memory and
// never waits.
type Lease struct {
	Held bool `json:"held"`
	// RemainingMS is how long the lease is still good, computed when the
	// answer is written; 0 when it is not held.
	RemainingMS int64 `json:"remaining_ms"`
	// LengthMS is the length of a grant.
	LengthMS     int64  `json:"length_ms"`
	ClusterID    string `json:"cluster_id"`
	NodeID       string `json:"node_id"`
	FeatureLevel int    `json:"feature_level"`
	// Reason says why it is not held (LeaseReasons), and Message says it in
	// words; both are empty when it is held.
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// LeaseReasons is every reason of an answer, with its words.
var LeaseReasons = map[string]string{
	"starting":    "skep-cluster has just started and has not yet asked the leader",
	"level":       "the cluster's feature level is below 2",
	"joining":     "this node is joining a cluster",
	"removed":     "this node was removed from its cluster",
	"no_leader":   "no leader is known, or it did not answer",
	"no_majority": "the leader could not confirm with a majority of the voters that it still leads",
	"refused":     "the leader refused, or its build does not know leases",
}
