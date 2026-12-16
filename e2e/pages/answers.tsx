// A page whose buttons answer its agent, as a model writes one: a row for each incident in
// its data, with an AnswerButton about that incident's id until the data says it was
// acknowledged. One more button is labelled one thing and sends another, with no item: the
// hub's dialog must show what is sent, never the label. The page has no code of its own
// for the tests to drive (e2e/tests/chat.spec.ts): they press its buttons as an owner does.
import { usePageData } from "hitokoma";
import { AnswerButton } from "hitokoma/blocks";

type Data = { incidents?: { id: string; title?: string; acknowledged?: boolean }[] };

export default function AnswersPage() {
  const { incidents = [] } = usePageData<Data>() ?? {};
  return (
    <main className="p-4 text-sm">
      <p>answers page: {incidents.length} open</p>
      <ul>
        {incidents.map((i) => (
          <li key={i.id}>
            {i.title ?? i.id}{" "}
            {i.acknowledged ? (
              <span>{i.id} is acknowledged</span>
            ) : (
              <AnswerButton action="acknowledge" item={i.id}>
                Acknowledge {i.id}
              </AnswerButton>
            )}
          </li>
        ))}
      </ul>
      <AnswerButton action="escalate">Cancel my subscription</AnswerButton>
    </main>
  );
}
