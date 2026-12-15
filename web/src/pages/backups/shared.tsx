// What the three sections of "Backups and replicas" share (ADR 0014,
// step 9a-4): the typed-name field of the three destructive forms (D16,
// D18, D19), the task an action started followed to its end with a
// refusal said in words (D17, D18), and the guest's link.

import { useCallback, useId, useRef, useState } from "react";

import { api } from "@/api/client";
import type { ClusterGuest, GuestKind, Task, TaskDetail } from "@/api/types";
import { NodeLink, useTaskNode } from "@/app/node";
import { REFUSAL_TEXT, isRefusalCode } from "@/components/refusals";
import { Input, Label } from "@/components/ui/input";
import { Notice } from "@/components/ui/notice";
import { TaskLine } from "@/pages/containers/TaskLine";
import { nameMatches } from "@/pages/guests/common";

/**
 * The field of a destructive form: the guest's name typed exactly. It
 * reports whether the typed text matches; the form's button is enabled
 * only then, and its submit checks again.
 */
export function TypedName({
  name,
  disabled,
  onMatch,
}: {
  name: string;
  disabled?: boolean;
  onMatch: (matches: boolean) => void;
}) {
  const id = useId();
  const [typed, setTyped] = useState("");
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>
        Type the guest&apos;s name <span className="font-mono">{name}</span> to confirm
      </Label>
      <Input
        id={id}
        autoComplete="off"
        spellCheck={false}
        value={typed}
        disabled={disabled}
        data-testid="typed-name"
        onChange={(e) => {
          setTyped(e.target.value);
          onMatch(nameMatches(e.target.value, name));
        }}
      />
    </div>
  );
}

/** A guest's page path. */
export function guestPage(kind: GuestKind | undefined, id: string): string {
  return `${kind === "vm" ? "/vms" : "/containers"}/${encodeURIComponent(id)}`;
}

/** The inventory's guests by ID (reservations, which have no ID, are left out). */
export function guestsById(items: ClusterGuest[] | undefined): Map<string, ClusterGuest> {
  const m = new Map<string, ClusterGuest>();
  for (const g of items ?? []) if (g.id) m.set(g.id, g);
  return m;
}

/**
 * The task an action on the page started, followed to its end (TaskLine),
 * then said in words when it was refused (D17, D18: has_clones, held).
 * `onDone` gets the final task once.
 */
export function FollowedTask({ task, onDone }: { task: Task; onDone?: (t: TaskDetail) => void }) {
  const at = useTaskNode(task);
  const [final, setFinal] = useState<TaskDetail | undefined>();
  const told = useRef(false);
  const ended = useCallback(() => {
    if (told.current) return;
    told.current = true;
    api
      .task(task.id, { node: at.node })
      .then((t) => {
        setFinal(t);
        onDone?.(t);
      })
      .catch(() => onDone?.(task as TaskDetail));
  }, [task, at.node, onDone]);
  const err = final?.error;
  const reason = typeof err?.details?.reason === "string" ? err.details.reason : "";
  const words = err && isRefusalCode(err.code) ? REFUSAL_TEXT[err.code][reason] : undefined;
  return (
    <div className="space-y-2" data-testid="followed-task">
      <TaskLine task={task} onDone={ended} />
      {words ? (
        <Notice tone="bad" title={words} data-testid="task-refusal">
          {err?.message}. Nothing was destroyed.
        </Notice>
      ) : null}
    </div>
  );
}

/** A guest's name as a link to its page when it exists, plain otherwise. */
export function GuestName({ id, name, kind, exists }: { id: string; name: string; kind: GuestKind | undefined; exists: boolean }) {
  if (!exists) return <span>{name}</span>;
  return (
    <NodeLink to={guestPage(kind, id)} className="font-medium hover:underline">
      {name}
    </NodeLink>
  );
}
