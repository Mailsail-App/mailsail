import { useId, useState, type ButtonHTMLAttributes, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes } from "react";
import { useTranslation } from "react-i18next";

import { Alert as ShadAlert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button as ShadButton } from "@/components/ui/button";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { cn } from "@/lib/utils";

import { languages, setLanguage, type Language } from "./i18n";

// The app's shared components, built on shadcn/ui (components/ui, Base UI underneath) in Mailsail's own look: the
// tokens in index.css feed both. Pages use these; reach for components/ui directly for menus, popovers and tabs.

/** Joins class names; later Tailwind classes win over earlier ones. */
export const cx = cn;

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

// Mailsail's button looks, over shadcn's variants of the same role.
const variants: Record<Variant, { base: "default" | "outline" | "destructive" | "ghost"; className: string }> = {
  primary: { base: "default", className: "bg-sail text-white hover:bg-sail-deep" },
  secondary: { base: "outline", className: "border-slate-300 bg-white text-ink hover:bg-sail-tint hover:text-ink" },
  danger: { base: "destructive", className: "border-red-200 bg-white text-danger hover:bg-red-50" },
  ghost: { base: "ghost", className: "text-sail-deep hover:bg-sail-tint hover:text-sail-deep" },
};

const buttonSizes = { sm: "h-9 px-3 text-[13px]", md: "h-11 px-4 text-sm", lg: "h-12 px-5 text-[15px]" };

export function Button({
  variant = "primary",
  size = "md",
  busy,
  className,
  children,
  type = "button",
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: "sm" | "md" | "lg"; busy?: boolean }) {
  const v = variants[variant];
  return (
    <ShadButton
      type={type}
      {...rest}
      variant={v.base}
      disabled={rest.disabled || busy}
      className={cn("gap-2 rounded-button font-semibold disabled:cursor-not-allowed disabled:opacity-60", buttonSizes[size], v.className, className)}
    >
      {busy && <span className="size-4 animate-spin rounded-full border-2 border-current border-r-transparent" aria-hidden="true" />}
      {children}
    </ShadButton>
  );
}

/** A square toolbar button holding only an icon; give it an aria-label (and a title for the tooltip). */
export function IconButton({ className, type = "button", ...rest }: ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <ShadButton
      type={type}
      {...rest}
      variant="ghost"
      size="icon"
      className={cn("size-11 rounded-field text-slate-700 hover:bg-sail-tint hover:text-slate-700 disabled:opacity-40 [&_svg:not([class*='size-'])]:size-5", className)}
    />
  );
}

/** Classes for a multi-line Textarea, matching TextField. */
// inputClass styles a compact Input (search boxes, inline fields) like the
// form fields.
export const inputClass = "rounded-field border-slate-300 bg-white px-3 text-sm text-ink placeholder:text-slate-400 md:text-sm dark:bg-white";

export const textareaClass = "rounded-field border-slate-300 bg-white px-3 py-2.5 text-[15px] font-normal md:text-[15px]";

const fieldClass =
  "h-[46px] rounded-field border-slate-300 bg-white px-3 text-[15px] text-ink placeholder:text-slate-400 md:text-[15px] " +
  "disabled:bg-slate-50 disabled:text-text2 disabled:opacity-100 dark:bg-white";

export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: (id: string) => ReactNode }) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id} className="text-[13px] font-semibold text-ink">
        {label}
      </Label>
      {children(id)}
      {hint && <p className="text-[13px] text-text2">{hint}</p>}
    </div>
  );
}

export function TextField({ label, hint, className, ...rest }: InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: ReactNode }) {
  return <Field label={label} hint={hint}>{(id) => <Input id={id} {...rest} className={cn(fieldClass, className)} />}</Field>;
}

// Selects stay native (shadcn's native-select look): the platform picker works best on phones, and callers keep
// their <option> children and change events.
const nativeSelect =
  "w-full min-w-0 rounded-field border border-slate-300 bg-white " +
  "text-ink outline-none transition-colors focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-60";

export function SelectField({ label, hint, children, ...rest }: SelectHTMLAttributes<HTMLSelectElement> & { label: string; hint?: ReactNode }) {
  return (
    <Field label={label} hint={hint}>
      {(id) => (
        <select id={id} {...rest} className={cn(nativeSelect, "h-[46px] px-3 text-[15px]")}>
          {children}
        </select>
      )}
    </Field>
  );
}

export function Select(props: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select {...props} className={cn(nativeSelect, "h-9 w-auto px-2 text-[13px]", props.className)} />;
}

const alertTones = {
  danger: "border-red-200 bg-red-50 text-red-900",
  warning: "border-amber-200 bg-amber-50 text-amber-900",
  info: "border-blue-200 bg-sail-tint text-blue-900",
  success: "border-green-200 bg-green-50 text-green-900",
};

export function Alert({ tone = "danger", children }: { tone?: "danger" | "warning" | "info" | "success"; children: ReactNode }) {
  if (!children) return null;
  return (
    <ShadAlert role={tone === "danger" ? "alert" : "status"} className={cn("block rounded-field px-3.5 py-3 text-sm", alertTones[tone])}>
      {children}
    </ShadAlert>
  );
}

export function Card({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <section data-slot="card" className={cn("rounded-card border border-border bg-card text-card-foreground", className)}>
      {children}
    </section>
  );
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
    <Badge className={cn("h-6 gap-1.5 rounded-full px-2.5 text-xs font-semibold", box)}>
      <span className={cn("size-1.5 rounded-full", dot)} aria-hidden="true" />
      {children}
    </Badge>
  );
}

export function Modal({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent showCloseButton={false} className="block max-h-[calc(100%-2rem)] overflow-y-auto rounded-card bg-card p-6 text-base shadow-xl sm:max-w-md">
        <DialogTitle className="mb-5 text-lg font-bold">{title}</DialogTitle>
        {children}
      </DialogContent>
    </Dialog>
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
  return (
    <p role="status" className="flex items-center justify-center gap-2.5 px-5 py-10 text-sm text-text2">
      <span className="size-4 animate-spin rounded-full border-2 border-sail/25 border-t-sail" aria-hidden="true" />
      {t("common.loading")}
    </p>
  );
}

/** The whole-page loading screen, the same as index.html's before the app starts. */
export function Splash() {
  const { t } = useTranslation();
  return (
    <div className="splash" role="status" aria-label={t("common.loading")}>
      <Logo className="" />
      <i />
    </div>
  );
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
        className={cn(nativeSelect, "h-8 w-auto px-2 text-[13px]")}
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
