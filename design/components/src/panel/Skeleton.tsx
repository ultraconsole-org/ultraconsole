import type { ReactNode } from "react";

/* Esqueletos de cada página: se muestran al instante mientras la página real se monta en segundo plano. */

export type SkeletonKind = "resumen" | "consola" | "split" | "table" | "cards" | "salud" | "ajustes" | "files" | "logs" | "blank";

const Bone = ({ className = "" }: { className?: string }) => <span className={`block animate-pulse rounded-md bg-[#151515] ${className}`} />;
const Box = ({ className = "", children }: { className?: string; children?: ReactNode }) => <div className={`rounded-xl border border-line bg-surface ${className}`}>{children}</div>;

function Header({ actions = 1 }: { actions?: number }) {
  return (
    <div className="flex items-end gap-6">
      <div className="flex flex-col gap-2.5">
        <Bone className="h-7 w-40" />
        <Bone className="h-3.5 w-64" />
      </div>
      <div className="ml-auto flex gap-2">
        {Array.from({ length: actions }, (_, i) => (
          <Bone key={i} className="h-8 w-28" />
        ))}
      </div>
    </div>
  );
}

function Rows({ n, cols = "grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)_80px_minmax(0,1fr)]" }: { n: number; cols?: string }) {
  return (
    <div>
      {Array.from({ length: n }, (_, i) => (
        <div key={i} className={`grid ${cols} items-center gap-4 border-b border-line px-4 py-3.5 last:border-b-0`}>
          <span className="flex items-center gap-3">
            <Bone className="size-6 shrink-0" />
            <Bone className="h-3.5 w-2/3" />
          </span>
          <Bone className="h-3.5 w-3/4" />
          <Bone className="h-3.5 w-12" />
          <Bone className="h-3.5 w-2/3" />
        </div>
      ))}
    </div>
  );
}

const pageCls = "mx-auto flex w-full max-w-[1320px] flex-col gap-5 px-8 pt-7 pb-16";
const fullCls = "flex h-[calc(100dvh-3.5rem)] flex-col gap-4 px-6 pt-5 pb-6";

export function PageSkeleton({ kind }: { kind: SkeletonKind }) {
  switch (kind) {
    case "blank":
      return <div className="min-h-[calc(100dvh-3.5rem)]" />;
    case "resumen":
      return (
        <div className="mx-auto flex h-[calc(100dvh-3.5rem)] min-h-[680px] w-full max-w-[1400px] flex-col gap-4 px-8 pt-6 pb-6">
          <div className="flex items-center gap-6">
            <Bone className="h-7 w-32" />
            <Bone className="h-3.5 w-96" />
            <div className="ml-auto flex gap-2">
              <Bone className="h-8 w-24" />
              <Bone className="h-8 w-28" />
            </div>
          </div>
          <div className="grid grid-cols-3 divide-x divide-line rounded-xl border border-line">
            {[0, 1, 2].map((i) => (
              <div key={i} className="flex items-center justify-between px-5 py-3.5">
                <div className="flex flex-col gap-2">
                  <Bone className="h-3 w-12" />
                  <Bone className="h-6 w-20" />
                </div>
                <Bone className="h-7 w-24" />
              </div>
            ))}
          </div>
          <div className="grid min-h-0 flex-1 grid-cols-[minmax(0,3fr)_minmax(240px,1fr)] gap-4">
            <Box className="flex flex-col gap-2.5 p-4">
              {Array.from({ length: 14 }, (_, i) => (
                <Bone key={i} className="h-3" />
              ))}
            </Box>
            <Box className="flex flex-col gap-3 p-4">
              {Array.from({ length: 7 }, (_, i) => (
                <Bone key={i} className="h-5" />
              ))}
            </Box>
          </div>
        </div>
      );
    case "consola":
      return (
        <div className={fullCls}>
          <div className="flex items-center gap-3">
            <Bone className="h-6 w-28" />
            <div className="ml-auto flex gap-2">
              <Bone className="h-8 w-24" />
              <Bone className="h-8 w-28" />
            </div>
          </div>
          <Box className="flex flex-1 flex-col gap-2.5 p-4">
            {Array.from({ length: 22 }, (_, i) => (
              <Bone key={i} className="h-3" />
            ))}
          </Box>
        </div>
      );
    case "logs":
      return (
        <div className={fullCls}>
          <div className="flex items-center gap-3">
            <Bone className="h-6 w-32" />
            <Bone className="ml-auto h-8 w-64" />
          </div>
          <div className="grid min-h-0 flex-1 grid-cols-[300px_minmax(0,1fr)] gap-4">
            <Box className="flex flex-col gap-3 p-3">
              {Array.from({ length: 9 }, (_, i) => (
                <Bone key={i} className="h-9" />
              ))}
            </Box>
            <Box className="flex flex-col gap-2.5 p-4">
              {Array.from({ length: 20 }, (_, i) => (
                <Bone key={i} className="h-3" />
              ))}
            </Box>
          </div>
        </div>
      );
    case "files":
      return (
        <div className={fullCls}>
          <div className="flex items-center gap-3">
            <Bone className="h-6 w-28" />
            <div className="ml-auto flex gap-2">
              <Bone className="h-8 w-20" />
              <Bone className="h-8 w-20" />
              <Bone className="h-8 w-20" />
            </div>
          </div>
          <div className="grid min-h-0 flex-1 grid-cols-[minmax(320px,2fr)_minmax(0,3fr)] gap-4">
            <Box>
              <Rows n={12} cols="grid-cols-[minmax(0,1fr)_60px_70px_20px]" />
            </Box>
            <Box className="flex flex-col gap-2.5 p-4">
              {Array.from({ length: 18 }, (_, i) => (
                <Bone key={i} className="h-3" />
              ))}
            </Box>
          </div>
        </div>
      );
    case "split":
      return (
        <div className={pageCls}>
          <Header />
          <Bone className="h-9 w-96" />
          <div className="grid grid-cols-[minmax(0,1fr)_340px] gap-5">
            <Box>
              <Rows n={10} />
            </Box>
            <Box className="flex flex-col gap-4 p-5">
              <Bone className="size-14" />
              <Bone className="h-4 w-1/2" />
              {Array.from({ length: 5 }, (_, i) => (
                <Bone key={i} className="h-3.5" />
              ))}
            </Box>
          </div>
        </div>
      );
    case "cards":
      return (
        <div className={pageCls}>
          <Header />
          <Bone className="h-9 w-80" />
          <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
            {Array.from({ length: 6 }, (_, i) => (
              <Box key={i} className="flex flex-col gap-3 p-4">
                <span className="flex items-center gap-3">
                  <Bone className="size-9" />
                  <span className="flex flex-1 flex-col gap-2">
                    <Bone className="h-3.5 w-1/2" />
                    <Bone className="h-3 w-1/3" />
                  </span>
                </span>
                <Bone className="h-3" />
                <Bone className="h-3 w-4/5" />
              </Box>
            ))}
          </div>
        </div>
      );
    case "salud":
      return (
        <div className={pageCls}>
          <Header />
          <Box className="flex flex-col gap-5 p-5">
            <div className="flex gap-8">
              {[0, 1, 2].map((i) => (
                <Bone key={i} className="h-7 w-28" />
              ))}
            </div>
            <div className="grid grid-cols-8 gap-6">
              {Array.from({ length: 8 }, (_, i) => (
                <div key={i} className="flex flex-col gap-2">
                  <Bone className="h-3 w-3/4" />
                  <Bone className="h-4" />
                </div>
              ))}
            </div>
          </Box>
          <Box>
            <Rows n={7} cols="grid-cols-[18px_minmax(0,1fr)_minmax(0,1.3fr)_200px]" />
          </Box>
        </div>
      );
    case "ajustes":
      return (
        <div className="mx-auto grid w-full max-w-[1180px] grid-cols-[200px_minmax(0,1fr)] gap-10 px-8 pt-7 pb-40">
          <div className="flex flex-col gap-3">
            <Bone className="mb-3 h-7 w-28" />
            {Array.from({ length: 8 }, (_, i) => (
              <Bone key={i} className="h-4 w-32" />
            ))}
          </div>
          <div className="flex flex-col gap-3 pt-14">
            <Bone className="h-4 w-24" />
            <Box>
              {Array.from({ length: 5 }, (_, i) => (
                <div key={i} className="flex min-h-[68px] items-center justify-between gap-8 border-b border-line px-5 last:border-b-0">
                  <span className="flex flex-col gap-2">
                    <Bone className="h-3.5 w-48" />
                    <Bone className="h-3 w-72" />
                  </span>
                  <Bone className="h-8 w-36" />
                </div>
              ))}
            </Box>
          </div>
        </div>
      );
    case "table":
    default:
      return (
        <div className={pageCls}>
          <Header />
          <Box>
            <Rows n={8} />
          </Box>
        </div>
      );
  }
}
