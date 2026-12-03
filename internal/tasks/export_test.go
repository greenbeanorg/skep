package tasks

// SetDequeuedHook sets the hook a worker runs between taking a task off
// the queue and running it. Call it before Start.
func SetDequeuedHook(e *Engine, f func(id string)) { e.dequeued = f }

// MaintenanceAllowed names the task types accepted in maintenance.
func MaintenanceAllowed() []string {
	var out []string
	for _, a := range maintenanceAllowed {
		n := a.typ
		if a.systemOnly {
			n += " (system)"
		}
		out = append(out, n)
	}
	return out
}
