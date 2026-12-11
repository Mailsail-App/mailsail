import { useEffect, useId, useState, type ButtonHTMLAttributes, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes } from "react";
import { useTranslation } from "react-i18next";

import { languages, setLanguage, type Language } from "./i18n";

export function cx(...parts: (string | false | null | undefined)[]) {
  return parts.filter(Boolean).join(" ");
}

export function Logo({ className = "size-9" }: { className?: string }) {
  return (
    <svg viewBox="0 0 120 120" className={className} aria-hidden="true">
      <rect width="120" height="120" rx="27" fill="#2563eb" />
      <path d="M40 18Q84 46 94 84H40Z" fill="#fff" />
      <path d="M40 18 66 58 40 84Z" fill="#bfdbfe" />
      <path d="M24 98q12-8 24 0t24 0 24 0" fill="none" stroke="#fff" strokeWidth="5" strokeLinecap="round" />
    </svg>
  );
}

type Variant = "primary" | "secondary" | "danger" | "ghost";

const variants: Record<Variant, string> = {
  primary: "bg-sail text-white hover:bg-sail-deep",
  secondary: "border border-slate-300 bg-white text-ink hover:bg-sail-tint",
  danger: "border border-red-200 bg-white text-danger hover:bg-red-50",
  ghost: "text-sail-deep hover:bg-sail-tint",
};

export function Button({
  variant = "primary",
  size = "md",
  busy,
  className,
  children,
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: "sm" | "md" | "lg"; busy?: boolean }) {
  return (
    <button
      type="button"
      {...rest}
      disabled={rest.disabled || busy}
      className={cx(
        "inline-flex shrink-0 items-center justify-center gap-2 rounded-button font-semibold transition-colors",
        "focus-visible:outline-3 focus-visible:outline-offset-2 focus-visible:outline-blue-300 disabled:cursor-not-allowed disabled:opacity-60",
        size === "sm" ? "h-9 px-3 text-[13px]" : size === "lg" ? "h-12 px-5 text-[15px]" : "h-11 px-4 text-sm",
        variants[variant],
        className,
      )}
    >
      {busy && <span className="size-4 animate-spin rounded-full border-2 border-current border-r-transparent" aria-hidden="true" />}
      {children}
    </button>
  );
}

const fieldClass =
  "h-[46px] w-full rounded-field border border-slate-300 bg-white px-3 text-[15px] text-ink placeholder:text-slate-400 " +
  "focus:border-sail focus:outline-3 focus:outline-blue-200 disabled:bg-slate-50 disabled:text-text2";

export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: (id: string) => ReactNode }) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <label htmlFor={id} className="text-[13px] font-semibold text-ink">
        {label}
      </label>
      {children(id)}
      {hint && <p className="text-[13px] text-text2">{hint}</p>}
    </div>
  );
}

export function TextField({ label, hint, className, ...rest }: InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: ReactNode }) {
  return <Field label={label} hint={hint}>{(id) => <input id={id} {...rest} className={cx(fieldClass, className)} />}</Field>;
}

export function SelectField({ label, hint, children, ...rest }: SelectHTMLAttributes<HTMLSelectElement> & { label: string; hint?: ReactNode }) {
  return (
    <Field label={label} hint={hint}>
      {(id) => (
        <select id={id} {...rest} className={fieldClass}>
          {children}
        </select>
      )}
    </Field>
  );
}

export function Select(props: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select {...props} className={cx("h-9 rounded-field border border-slate-300 bg-white px-2 text-[13px] focus:border-sail focus:outline-3 focus:outline-blue-200", props.className)} />;
}

export function Alert({ tone = "danger", children }: { tone?: "danger" | "warning" | "info" | "success"; children: ReactNode }) {
  if (!children) return null;
  const tones = {
    danger: "border-red-200 bg-red-50 text-red-900",
    warning: "border-amber-200 bg-amber-50 text-amber-900",
    info: "border-blue-200 bg-sail-tint text-blue-900",
    success: "border-green-200 bg-green-50 text-green-900",
  };
  return (
    <div role={tone === "danger" ? "alert" : "status"} className={cx("rounded-field border px-3.5 py-3 text-sm", tones[tone])}>
      {children}
    </div>
  );
}

export function Card({ className, children }: { className?: string; children: ReactNode }) {
  return <section className={cx("rounded-card border border-line bg-white", className)}>{children}</section>;
}

export type ChipTone = "pass" | "mismatch" | "missing" | "neutral" | "info";

const chipTones: Record<ChipTone, [string, string]> = {
  pass: ["bg-green-100 text-green-900", "bg-success"],
  mismatch: ["bg-amber-100 text-amber-900", "bg-warning"],
  missing: ["bg-red-100 text-red-900", "bg-danger"],
  neutral: ["bg-slate-100 text-slate-700", "bg-slate-400"],
  info: ["bg-sail-soft text-blue-900", "bg-sail"],
};

export function Chip({ tone, children }: { tone: ChipTone; children: ReactNode }) {
  const [box, dot] = chipTones[tone];
  return (
    <span className={cx("inline-flex h-6 items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 text-xs font-semibold", box)}>
      <span className={cx("size-1.5 rounded-full", dot)} aria-hidden="true" />
      {children}
    </span>
  );
}

export function Modal({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  const titleId = useId();
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);
  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/40 p-4" onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div role="dialog" aria-modal="true" aria-labelledby={titleId} className="max-h-full w-full max-w-md overflow-y-auto rounded-card bg-white p-6 shadow-xl">
        <h2 id={titleId} className="mb-5 text-lg font-bold">
          {title}
        </h2>
        {children}
      </div>
    </div>
  );
}

export function PageHeader({ title, description, action }: { title: string; description?: string; action?: ReactNode }) {
  return (
    <header className="mb-6 flex flex-wrap items-start justify-between gap-4">
      <div>
        <h1 className="text-[28px] font-bold leading-tight tracking-tight">{title}</h1>
        {description && <p className="mt-1.5 max-w-2xl text-[15px] text-text2">{description}</p>}
      </div>
      {action}
    </header>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="px-5 py-10 text-center text-sm text-text2">{children}</p>;
}

export function Loading() {
  const { t } = useTranslation();
  return <p className="px-5 py-10 text-center text-sm text-text2">{t("common.loading")}</p>;
}

export function CopyButton({ value, label }: { value: string; label?: string }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  return (
    <Button
      variant="secondary"
      size="sm"
      aria-label={label}
      onClick={() => {
        void navigator.clipboard.writeText(value).then(() => {
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        });
      }}
    >
      {copied ? t("common.copied") : t("common.copy")}
    </Button>
  );
}

export function LanguageSwitch({ className }: { className?: string }) {
  const { t, i18n } = useTranslation();
  return (
    <label className={cx("inline-flex items-center gap-2 text-[13px] text-text2", className)}>
      <span className="sr-only">{t("language.label")}</span>
      <select
        value={i18n.resolvedLanguage}
        onChange={(e) => setLanguage(e.target.value as Language)}
        className="h-8 rounded-field border border-slate-300 bg-white px-2 text-[13px] text-ink focus:border-sail focus:outline-3 focus:outline-blue-200"
      >
        {languages.map((lang) => (
          <option key={lang} value={lang}>
            {t(`language.${lang}`)}
          </option>
        ))}
      </select>
    </label>
  );
}

export function useDateFormat() {
  const { i18n } = useTranslation();
  const fmt = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "medium", timeStyle: "short" });
  return (iso: string | null | undefined) => (iso ? fmt.format(new Date(iso)) : "—");
}
