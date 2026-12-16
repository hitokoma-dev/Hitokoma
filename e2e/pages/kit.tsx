// Checks the kit works inside the sealed frame: Tailwind styles apply, the style's font
// (Geist) loads, and a Recharts chart renders, all under the frame's CSP.

import { usePageData } from "hitokoma";
import { Bar, BarChart } from "recharts";

export default function KitCheck() {
  const data = usePageData<{ bars: { n: number }[] }>();
  return (
    <main className="p-6">
      <h1 className="text-xl font-semibold" data-testid="title">
        Kit check
      </h1>
      <div className="mt-4 rounded-lg border p-4" data-testid="box">
        A box
      </div>
      <BarChart width={400} height={160} data={data.bars}>
        <Bar dataKey="n" fill="var(--chart-1)" isAnimationActive={false} />
      </BarChart>
    </main>
  );
}
