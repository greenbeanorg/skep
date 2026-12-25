// Stop and Force stop while a guest moves (ADR 0014 amendment 11, D14): the
// agent accepts them, and the move goes on.

import { useGuestMove } from "./move";

/** Whether a power action stops the guest: accepted while it moves. */
export function isStop(action: string): boolean {
  return action === "stop" || action === "force_stop";
}

export function StopWhileMoving() {
  const { moving } = useGuestMove();
  if (!moving) return null;
  return (
    <span className="basis-full text-xs text-muted-foreground" data-testid="stop-while-moving">
      It can be stopped now, but a guest that ran when the move began is started again all the same.
    </span>
  );
}
