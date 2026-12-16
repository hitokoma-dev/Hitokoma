// AnswerButton: a reader's answer to the agent, sent only after the hub asks them.

import type { ReactNode } from "react";
import { answer, useAnswerSent, useReadOnly } from "../post";
import { cx } from "./shared";

/**
 * A button that answers the agent: `action` (such as "acknowledge") and the `item` it's
 * about (a value from the page's data, such as an incident's id). Hitokoma asks the reader
 * first, showing exactly what will be sent; once it's sent, the button says so. A reader
 * who can only read the page gets the button disabled: only the page's owner can answer.
 */
export function AnswerButton({
  action,
  item,
  children,
  className,
}: {
  action: string;
  item?: string;
  children: ReactNode;
  className?: string;
}) {
  const sent = useAnswerSent(action, item);
  const readOnly = useReadOnly();
  return (
    <button
      type="button"
      className={cx("hk-answer", className)}
      disabled={sent || readOnly}
      title={readOnly ? "Only this page's owner can answer" : undefined}
      onClick={readOnly ? undefined : () => answer(action, item)}
    >
      {sent ? "Sent" : children}
    </button>
  );
}
