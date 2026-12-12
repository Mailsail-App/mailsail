import { Children, Fragment, isValidElement, useId, useMemo, useRef, useState, type ButtonHTMLAttributes, type InputHTMLAttributes, type PointerEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { Alert as ShadAlert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button as ShadButton } from "@/components/ui/button";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select as ShadSelect, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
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

// Mailsail's button looks, refined with Mailflare's crisp contrast and proportions.
const variants: Record<Variant, { base: "default" | "outline" | "destructive" | "ghost"; className: string }> = {
  primary: { base: "default", className: "bg-sail text-white shadow-2xs hover:bg-sail-deep" },
  secondary: { base: "outline", className: "border-line bg-surface text-ink hover:bg-surface-muted hover:text-ink" },
  danger: {
    base: "outline",
    className:
      "border-red-200 bg-surface text-danger hover:bg-red-50 hover:text-danger " +
      "dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-300 dark:hover:bg-red-500/20 dark:hover:text-red-200",
  },
  ghost: { base: "ghost", className: "text-text2 hover:bg-surface-muted hover:text-ink" },
};

const buttonSizes = {
  sm: "h-8 rounded-lg px-3 text-xs",
  md: "h-9 rounded-xl px-4 text-sm",
  lg: "h-11 rounded-xl px-5 text-sm",
};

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
      className={cn("gap-2 font-medium disabled:cursor-not-allowed disabled:opacity-50", buttonSizes[size], v.className, className)}
    >
      {busy && <span className="size-3.5 animate-spin rounded-full border-2 border-current border-r-transparent" aria-hidden="true" />}
      {children}
    </ShadButton>
  );
}

/** A compact circular toolbar button with a centre-expanding hover halo (Mailflare pattern). */
export function IconButton({ className, type = "button", ...rest }: ButtonHTMLAttributes<HTMLButtonElement>) {
  return (
    <ShadButton
      type={type}
      {...rest}
      variant="ghost"
      size="icon"
      className={cn(
        "relative isolate size-8 shrink-0 rounded-full text-text2 hover:bg-transparent hover:text-ink disabled:opacity-40 " +
          "before:absolute before:inset-0 before:-z-10 before:scale-0 before:rounded-full before:bg-ink/6 before:opacity-0 " +
          "before:transition-[scale,opacity] before:duration-150 before:ease-out " +
          "hover:before:scale-100 hover:before:opacity-100 focus-visible:before:scale-100 focus-visible:before:opacity-100 " +
          "dark:before:bg-white/10 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
    />
  );
}

/** Classes for a compact Input (search boxes, inline fields) matching the form fields. */
export const inputClass =
  "rounded-lg border-line bg-surface px-3 text-sm text-ink placeholder:text-text2/70 focus-visible:border-sail focus-visible:ring-2 focus-visible:ring-sail/20 md:text-sm";

export const textareaClass =
  "rounded-lg border-line bg-surface px-3 py-2 text-sm font-normal text-ink placeholder:text-text2/70 focus-visible:border-sail focus-visible:ring-2 focus-visible:ring-sail/20 md:text-sm";

const fieldClass =
  "h-10 rounded-lg border-line bg-surface px-3 text-sm text-ink placeholder:text-text2/70 " +
  "focus-visible:border-sail focus-visible:ring-2 focus-visible:ring-sail/20 " +
  "disabled:bg-surface-subtle disabled:text-text2 disabled:opacity-100 md:text-sm";

export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: (id: string) => ReactNode }) {
  const id = useId();
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id} className="text-[13px] font-medium text-ink">
        {label}
      </Label>
      {children(id)}
      {hint && <p className="text-xs text-text2">{hint}</p>}
    </div>
  );
}

export function TextField({ label, hint, className, ...rest }: InputHTMLAttributes<HTMLInputElement> & { label: string; hint?: ReactNode }) {
  return <Field label={label} hint={hint}>{(id) => <Input id={id} {...rest} className={cn(fieldClass, className)} />}</Field>;
}

const EMPTY_SELECT_VALUE = "__mailsail_select_empty__";

interface ParsedOption {
  value: string;
  label: ReactNode;
  disabled?: boolean;
}

function textOf(node: ReactNode): string {
  if (node === null || node === undefined || typeof node === "boolean") return "";
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(textOf).join("");
  if (isValidElement<{ children?: ReactNode }>(node)) return textOf(node.props.children);
  return "";
}

// Reads <option> children (including inside fragments, arrays and conditionals) so callers keep the familiar native API.
function parseOptions(children: ReactNode): ParsedOption[] {
  const options: ParsedOption[] = [];
  Children.forEach(children, (child) => {
    if (!isValidElement<{ value?: string | number; disabled?: boolean; children?: ReactNode }>(child)) return;
    if (child.type === Fragment || child.type === "optgroup") {
      options.push(...parseOptions(child.props.children));
      return;
    }
    if (child.type !== "option") return;
    options.push({
      value: String(child.props.value ?? textOf(child.props.children)),
      label: child.props.children,
      disabled: child.props.disabled,
    });
  });
  return options;
}

export interface SelectChangeEvent {
  target: { value: string; name?: string };
  currentTarget: { value: string; name?: string };
}

export interface SelectProps {
  id?: string;
  name?: string;
  form?: string;
  value?: string | number;
  defaultValue?: string | number;
  disabled?: boolean;
  required?: boolean;
  className?: string;
  children?: ReactNode;
  onChange?: (e: SelectChangeEvent) => void;
  "aria-label"?: string;
  "aria-labelledby"?: string;
  "aria-describedby"?: string;
}

/** Custom popover select backed by Base UI that accepts standard <option> children. */
export function Select({
  id,
  name,
  form,
  value,
  defaultValue,
  disabled,
  required,
  className,
  children,
  onChange,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  "aria-describedby": ariaDescribedBy,
}: SelectProps) {
  const options = useMemo(() => parseOptions(children), [children]);
  const hasEmptyOption = options.some((o) => o.value === "");
  const toInternal = (raw: string) => (raw === "" && hasEmptyOption ? EMPTY_SELECT_VALUE : raw);
  const [uncontrolled, setUncontrolled] = useState(defaultValue === undefined ? "" : String(defaultValue));
  const current = value === undefined ? uncontrolled : String(value);
  const internalValue = current === "" && !hasEmptyOption ? null : toInternal(current);
  const items = useMemo(
    () => options.map((o) => ({ value: o.value === "" && hasEmptyOption ? EMPTY_SELECT_VALUE : o.value, label: o.label })),
    [options, hasEmptyOption],
  );

  const handleValueChange = (next: string | null) => {
    if (next === null) return;
    const raw = next === EMPTY_SELECT_VALUE ? "" : next;
    if (value === undefined) setUncontrolled(raw);
    onChange?.({ target: { value: raw, name }, currentTarget: { value: raw, name } });
  };

  return (
    <ShadSelect value={internalValue} onValueChange={handleValueChange} items={items} disabled={disabled} required={required} name={name} form={form}>
      <SelectTrigger
        id={id}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledBy}
        aria-describedby={ariaDescribedBy}
        className={cn("h-8 w-auto min-w-0 px-2.5 text-[13px]", className)}
      >
        <SelectValue className="truncate" />
      </SelectTrigger>
      <SelectContent>
        {options.map((option, idx) => (
          <SelectItem key={`${option.value}-${idx}`} value={toInternal(option.value)} disabled={option.disabled}>
            {option.label}
          </SelectItem>
        ))}
      </SelectContent>
    </ShadSelect>
  );
}

export function SelectField({ label, hint, className, children, ...rest }: SelectProps & { label: string; hint?: ReactNode }) {
  return (
    <Field label={label} hint={hint}>
      {(id) => (
        <Select id={id} {...rest} className={cn("h-10 w-full px-3 text-sm", className)}>
          {children}
        </Select>
      )}
    </Field>
  );
}

const alertTones = {
  danger: "border-red-200 bg-red-50 text-red-900 dark:border-red-500/30 dark:bg-red-500/10 dark:text-red-200",
  warning: "border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-200",
  info: "border-blue-200/80 bg-sail-tint text-blue-900 dark:border-blue-400/25 dark:bg-blue-500/10 dark:text-blue-200",
  success: "border-green-200 bg-green-50 text-green-900 dark:border-emerald-500/30 dark:bg-emerald-500/10 dark:text-emerald-200",
};

export function Alert({ tone = "danger", children }: { tone?: "danger" | "warning" | "info" | "success"; children: ReactNode }) {
  if (!children) return null;
  return (
    <ShadAlert role={tone === "danger" ? "alert" : "status"} className={cn("block rounded-xl px-3.5 py-2.5 text-sm", alertTones[tone])}>
      {children}
    </ShadAlert>
  );
}

export function Card({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <section
      data-slot="card"
      className={cn("rounded-2xl bg-card text-card-foreground shadow-[0_1px_2px_rgba(15,23,42,0.04)] ring-1 ring-line/80", className)}
    >
      {children}
    </section>
  );
}

/** Two-column setting row (label & hint left, compact control right) inspired by Mailflare. */
export function SettingRow({ label, hint, children, className }: { label: string; hint?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <div className={cn("flex flex-col gap-3 py-4 first:pt-0 last:pb-0 sm:flex-row sm:items-center sm:justify-between sm:gap-6", className)}>
      <div className="min-w-0 flex-1">
        <div className="text-sm font-medium text-ink">{label}</div>
        {hint && <p className="mt-0.5 text-xs text-text2">{hint}</p>}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

export type ChipTone = "pass" | "mismatch" | "missing" | "neutral" | "info";

const chipTones: Record<ChipTone, [string, string]> = {
  pass: ["bg-green-100 text-green-900 dark:bg-emerald-500/15 dark:text-emerald-300", "bg-success"],
  mismatch: ["bg-amber-100 text-amber-900 dark:bg-amber-500/15 dark:text-amber-300", "bg-warning"],
  missing: ["bg-red-100 text-red-900 dark:bg-red-500/15 dark:text-red-300", "bg-danger"],
  neutral: ["bg-surface-muted text-text2", "bg-text2/50"],
  info: ["bg-sail-soft text-blue-900 dark:bg-blue-500/15 dark:text-blue-300", "bg-sail"],
};

export function Chip({ tone, children }: { tone: ChipTone; children: ReactNode }) {
  const [box, dot] = chipTones[tone];
  return (
    <Badge className={cn("h-6 gap-1.5 rounded-full border-0 px-2.5 text-xs font-medium", box)}>
      <span className={cn("size-1.5 rounded-full", dot)} aria-hidden="true" />
      {children}
    </Badge>
  );
}

export function Modal({ title, onClose, children }: { title: string; onClose: () => void; children: ReactNode }) {
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent showCloseButton={false} className="block max-h-[calc(100%-2rem)] overflow-y-auto rounded-2xl border border-line/60 bg-card p-6 text-base shadow-2xl sm:max-w-md">
        <DialogTitle className="mb-4 text-lg font-semibold tracking-tight text-ink">{title}</DialogTitle>
        {children}
      </DialogContent>
    </Dialog>
  );
}

export function PageHeader({ title, description, action }: { title: string; description?: string; action?: ReactNode }) {
  return (
    <header className="mb-6 flex flex-wrap items-start justify-between gap-4">
      <div>
        <h1 className="text-2xl font-bold leading-tight tracking-tight text-ink">{title}</h1>
        {description && <p className="mt-1 max-w-2xl text-sm text-text2">{description}</p>}
      </div>
      {action}
    </header>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="px-5 py-12 text-center text-sm text-text2">{children}</p>;
}

export function Skeleton({ className }: { className?: string }) {
  return <span aria-hidden="true" className={cn("block animate-pulse rounded-md bg-surface-muted", className)} />;
}

export function SkeletonRows({ count = 6 }: { count?: number }) {
  return (
    <div className="divide-y divide-line-subtle" aria-hidden="true">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className="flex flex-col gap-2 px-4 py-3.5">
          <div className="flex items-center justify-between gap-3">
            <Skeleton className="h-3.5 w-32" />
            <Skeleton className="h-3 w-12" />
          </div>
          <Skeleton className="h-3.5 w-3/4" />
          <Skeleton className="h-3 w-11/12" />
        </div>
      ))}
    </div>
  );
}

/** Drag handle placed on the edge of a resizable pane. */
export function ResizeHandle({
  label,
  onResizeStart,
  onResize,
  onResizeEnd,
}: {
  label: string;
  onResizeStart?: () => void;
  onResize: (deltaX: number) => void;
  onResizeEnd?: () => void;
}) {
  const startX = useRef<number | null>(null);
  const [dragging, setDragging] = useState(false);

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    startX.current = e.clientX;
    setDragging(true);
    onResizeStart?.();
  };
  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (startX.current === null) return;
    onResize(e.clientX - startX.current);
  };
  const finish = () => {
    if (startX.current === null) return;
    startX.current = null;
    setDragging(false);
    onResizeEnd?.();
  };

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={label}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={finish}
      onPointerCancel={finish}
      className="group absolute inset-y-0 -right-1.5 z-20 hidden w-3 cursor-col-resize select-none lg:flex lg:justify-center"
    >
      <span className={cn("h-full w-0.5 transition-colors", dragging ? "bg-sail" : "bg-transparent group-hover:bg-sail/40")} />
    </div>
  );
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
      <Logo className="splash-logo" />
      <span className="splash-track">
        <span className="splash-bar" />
      </span>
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
    <Select
      aria-label={t("language.label")}
      value={i18n.resolvedLanguage}
      onChange={(e) => void setLanguage(e.target.value as Language)}
      className={cn("h-8 w-auto px-2.5 text-[13px]", className)}
    >
      {languages.map((lang) => (
        <option key={lang} value={lang}>
          {t(`language.${lang}`)}
        </option>
      ))}
    </Select>
  );
}

export function useDateFormat() {
  const { i18n } = useTranslation();
  const fmt = new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: "medium", timeStyle: "short" });
  return (iso: string | null | undefined) => (iso ? fmt.format(new Date(iso)) : "—");
}
