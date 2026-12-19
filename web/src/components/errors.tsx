import type { ApiError } from "@/api/client";
import { NodeLink, useClusterNodes } from "@/app/node";
import { describeRefusal } from "@/components/refusals";
import { Notice } from "@/components/ui/notice";

/** toApiError's code for anything thrown that is not an answer (api/client.ts). */
const CODE_CLIENT = "client_error";

/** The codes of a forward that could not be made (step 8e-1, D37). */
export const FORWARD_CODES = ["node_unreachable", "node_behind", "node_clock_skew", "node_version_mismatch"] as const;

/**
 * The request named a node no member has (a stale address): 404 not_found
 * from the forwarding check, with details.reason "unknown_node" and
 * details.node the name or ID as it was asked (internal/api/forward.go).
 * Recognised by the reason alone, never by the message.
 */
export function isUnknownNode(error: ApiError): boolean {
  return error.status === 404 && error.code === "not_found" && error.details?.reason === "unknown_node";
}

/** Whether an error is about the node a request named: a forward that failed, or an unknown node. */
export function isNodeError(error: ApiError): boolean {
  return (FORWARD_CODES as readonly string[]).includes(error.code) || isUnknownNode(error);
}

/**
 * A forward that could not be made, in plain words (web run W2, D8): one
 * text per code, naming the node. For a change, an unknown outcome says so
 * (the request is never repeated), and not_written says nothing was done.
 */
function describeForward(error: ApiError): { title: string; text: string } | undefined {
  if (!(FORWARD_CODES as readonly string[]).includes(error.code)) return undefined;
  const d = error.details ?? {};
  const name = String(d.node_name || d.node_id || error.node || "the other node");
  const change = error.method !== "GET";
  if (change && d.outcome === "unknown") {
    return {
      title: `The outcome on ${name} is unknown`,
      text:
        `The request was sent to ${name} and no complete answer came back, so whether it was carried out is unknown. ` +
        `It was not repeated. Look at the current state on ${name} (its task list) before you try again.`,
    };
  }
  const done = change ? " Nothing was done." : "";
  switch (error.code) {
    case "node_unreachable":
      return {
        title: `${name} cannot be reached`,
        text:
          `This node could not reach skep-api on ${name}, or ${name} does not accept requests from this node now.` +
          (d.outcome === "unknown" ? " No complete answer came back." : "") +
          done,
      };
    case "node_behind":
      return {
        title: `${name} has not caught up yet`,
        text: `${name} has not yet received the latest change to your account. Try again in a few seconds.${done}`,
      };
    case "node_clock_skew":
      return {
        title: `${name}'s clock is too far off`,
        text: `The clocks of this node and ${name} are more than 15 seconds apart, so ${name} refuses requests from this node. Check the time service on both.${done}`,
      };
    default:
      return {
        title: `${name} runs another build`,
        text: `${name} runs a build that does not serve this request. This ends when every node runs the same build.${done}`,
      };
  }
}

/** What to tell the user about an error (ADR 0008, decision 5). */
export function describeError(error: ApiError): { title: string; text: string } {
  // A change that was sent and got no answer (step 9a-4, D7): its outcome
  // is unknown, which "cannot be reached" would hide.
  if (error.code === "outcome_unknown" && error.status === 0) {
    return { title: "The outcome is unknown", text: `${error.message}.` };
  }
  // Anything thrown that is not an answer (toApiError), for example a body
  // cut short: skep-api did answer (review fix F4).
  if (error.code === CODE_CLIENT && error.status === 0) {
    return {
      title: "The answer could not be read",
      text: "skep-api answered, but the answer was cut short or was not what this page expects. Reload; if it stays, look at the browser's console.",
    };
  }
  if (error.isNetwork) {
    return { title: "skep-api cannot be reached", text: "Check that the service is running on the host." };
  }
  if (error.isAgentUnavailable) {
    return { title: "The host agent is not reachable", text: "skep-api answers, but skep-agent does not." };
  }
  if (error.code === "no_quorum") {
    const quorum = describeNoQuorum(error);
    if (quorum) return quorum;
  }
  const forward = describeForward(error);
  if (forward) return forward;
  if (isUnknownNode(error)) {
    const asked = error.details?.node;
    const node = error.node || (typeof asked === "string" && asked !== "" ? asked : undefined);
    if (node === undefined) {
      return {
        title: "No such node",
        text: "The address names a node that is not a member of this cluster: the link may be out of date.",
      };
    }
    return {
      title: `No node is named ${node}`,
      text: `The address names ${node}, which is not a member of this cluster: the link may be out of date.`,
    };
  }
  const refusal = describeRefusal(error);
  if (refusal) return refusal;
  if (error.code === "cluster_refused") {
    return { title: "The cluster refused", text: `${error.message}. Nothing was written.` };
  }
  switch (error.status) {
    case 403:
      return error.code === "forbidden" && error.details?.permission !== undefined
        ? { title: "Your role does not allow this", text: `It needs the permission ${String(error.details.permission)}.` }
        : { title: "The request was refused", text: error.message };
    case 404:
      return { title: "Not found", text: error.message };
    case 429:
      return { title: "Too many attempts", text: `Wait ${error.retryAfter ?? "a few"} seconds and try again.` };
    case 500:
      return { title: "Something went wrong on the server", text: "Give the request ID below to the administrator." };
  }
  if (error.status >= 500) {
    return { title: "The service is not available", text: error.message };
  }
  return { title: "The request failed", text: error.message };
}

/**
 * The refusals of a node without quorum and of a degraded session (web run
 * W1, D5, D8), in plain words. Buttons stay enabled; the refusal is shown
 * here, wherever an error is shown.
 */
function describeNoQuorum(error: ApiError): { title: string; text: string } | undefined {
  const reason = error.details?.reason;
  const outcome = error.details?.outcome;
  // The outcome comes first: whatever the reason, an unknown outcome is
  // never shown as "nothing was written".
  if (outcome === "unknown") {
    return {
      title: "The outcome is unknown",
      text: `${error.message}. It was not repeated: look at the current state before you try again.`,
    };
  }
  if (reason === "degraded_session") {
    return {
      title: "Refused: this session was opened without quorum",
      text:
        "A session opened while the cluster had no quorum may only read, run power actions and cancel tasks. " +
        "Nothing was written. Log in again once the cluster has quorum.",
    };
  }
  if (reason === "no_quorum") {
    return {
      title: "Refused: this node has no quorum",
      text:
        "Without quorum only reading, power actions and task cancellation are served. Nothing was written. " +
        "Try again once the cluster has quorum.",
    };
  }
  if (outcome === "not_written") {
    return { title: "Nothing was written", text: error.message };
  }
  return undefined;
}

/**
 * The button back to the node logged in to (D8), under an error about the
 * selected node, while one is selected.
 */
function BackHome({ error }: { error: ApiError }) {
  const { goHome, homeName } = useClusterNodes();
  if (!goHome || error.node === undefined || !isNodeError(error)) return null;
  return (
    <button type="button" className="font-medium underline underline-offset-2" onClick={goHome} data-testid="back-home">
      Back to {homeName ?? "the node you are logged in to"}
    </button>
  );
}

/**
 * The task a resource_busy names (step 9a-4, D17), as a link on the node
 * in scope: the guest's owner on its page, the selected node on a node
 * page.
 */
function BusyTask({ error }: { error: ApiError }) {
  const id = error.details?.task_id;
  if (error.code !== "resource_busy" || typeof id !== "string" || id === "") return null;
  return (
    <NodeLink to={`/tasks/${encodeURIComponent(id)}`} className="font-medium underline underline-offset-2" data-testid="busy-task">
      the task it waits for
    </NodeLink>
  );
}

/** Shows an API error. With `stale`, it sits above data that is still shown. */
export function ErrorNotice({
  error,
  onRetry,
  stale,
  className,
}: {
  error: ApiError;
  onRetry?: () => void;
  stale?: boolean;
  className?: string;
}) {
  const { title, text } = describeError(error);
  return (
    <Notice tone="bad" title={title} className={className ?? "mb-4"}>
      <p>
        {text}
        {stale ? " Showing the last data received." : ""}
      </p>
      <div className="mt-1 flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
        <span className="font-mono">{error.code}</span>
        {error.requestId ? <span className="font-mono">request {error.requestId}</span> : null}
        {onRetry ? (
          <button type="button" className="underline underline-offset-2" onClick={onRetry}>
            Try again
          </button>
        ) : null}
        <BusyTask error={error} />
        <BackHome error={error} />
      </div>
    </Notice>
  );
}

/** A short inline form error with the request ID. */
export function InlineError({ error }: { error: ApiError }) {
  const { title, text } = describeError(error);
  return (
    <Notice tone="bad" title={title}>
      <p>{text}</p>
      {error.requestId ? <p className="mt-1 font-mono text-xs text-muted-foreground">request {error.requestId}</p> : null}
      <div className="mt-1 flex flex-wrap gap-3 text-xs">
        <BusyTask error={error} />
        <BackHome error={error} />
      </div>
    </Notice>
  );
}
