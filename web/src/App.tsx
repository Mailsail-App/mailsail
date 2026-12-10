import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { languages, setLanguage, type Language } from "./i18n";

type CheckName = "database" | "storage";
type CheckState = "ok" | "unavailable";

interface Readiness {
  status: CheckState;
  checks: Partial<Record<CheckName, CheckState>>;
}

async function fetchReadiness(): Promise<Readiness> {
  const res = await fetch("/readyz");
  // 503 still carries a JSON body describing which check failed.
  if (res.status !== 200 && res.status !== 503) {
    throw new Error(`unexpected status ${res.status}`);
  }
  return (await res.json()) as Readiness;
}

export function App() {
  const { t, i18n } = useTranslation();
  const { data, isPending, isError, isFetching, refetch } = useQuery({
    queryKey: ["readyz"],
    queryFn: fetchReadiness,
    refetchInterval: 15_000,
    retry: false,
  });

  const headline = isPending
    ? t("status.loading")
    : isError
      ? t("status.unreachable")
      : data.status === "ok"
        ? t("status.ready")
        : t("status.unavailable");
  const healthy = !isPending && !isError && data.status === "ok";
  const checks = (data ? Object.entries(data.checks) : []) as [CheckName, CheckState][];

  return (
    <div className="flex min-h-screen flex-col bg-slate-50 text-slate-900 dark:bg-slate-950 dark:text-slate-100">
      <header className="flex items-center justify-between px-6 py-4">
        <span className="text-lg font-semibold tracking-tight">{t("app.name")}</span>
        <label className="flex items-center gap-2 text-sm text-slate-600 dark:text-slate-400">
          <span>{t("language.label")}</span>
          <select
            className="rounded-md border border-slate-300 bg-white px-2 py-1 text-slate-900 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100"
            value={i18n.resolvedLanguage}
            onChange={(e) => setLanguage(e.target.value as Language)}
          >
            {languages.map((lang) => (
              <option key={lang} value={lang}>
                {t(`language.${lang}`)}
              </option>
            ))}
          </select>
        </label>
      </header>

      <main className="mx-auto flex w-full max-w-md flex-1 flex-col justify-center gap-6 px-6 pb-24">
        <p className="text-balance text-slate-600 dark:text-slate-400">{t("app.tagline")}</p>

        <section className="rounded-xl border border-slate-200 bg-white p-5 shadow-sm dark:border-slate-800 dark:bg-slate-900">
          <h1 className="text-sm font-medium text-slate-500 dark:text-slate-400">{t("status.title")}</h1>
          <p className="mt-1 flex items-center gap-2 text-xl font-semibold" role="status">
            <span
              aria-hidden
              className={`size-2.5 rounded-full ${isPending ? "bg-slate-400" : healthy ? "bg-emerald-500" : "bg-red-500"}`}
            />
            {headline}
          </p>

          {checks.length > 0 && (
            <dl className="mt-4 divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {checks.map(([name, state]) => (
                <div key={name} className="flex justify-between py-2">
                  <dt>{t(`status.checks.${name}`)}</dt>
                  <dd className={state === "ok" ? "text-emerald-600 dark:text-emerald-400" : "text-red-600 dark:text-red-400"}>
                    {t(`status.state.${state}`)}
                  </dd>
                </div>
              ))}
            </dl>
          )}

          <button
            type="button"
            className="mt-4 rounded-md bg-slate-900 px-3 py-1.5 text-sm font-medium text-white hover:bg-slate-700 disabled:opacity-50 dark:bg-slate-100 dark:text-slate-900 dark:hover:bg-slate-300"
            disabled={isFetching}
            onClick={() => void refetch()}
          >
            {t("status.retry")}
          </button>
        </section>
      </main>
    </div>
  );
}
