import type { IconSearch } from "@tabler/icons-react";

export function Placeholder({ label, icon: I }: { label: string; icon: typeof IconSearch }) {
  return (
    <div className="flex flex-1 flex-col px-8 pt-7">
      <h1 className="text-2xl font-semibold tracking-tight">{label}</h1>
      <div className="mt-6 grid flex-1 place-items-center rounded-xl border border-dashed border-line mb-8">
        <I className="size-8 text-[#2e2e2e]" stroke={1.5} />
      </div>
    </div>
  );
}
