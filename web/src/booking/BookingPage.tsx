import { useMutation, useQuery } from "@tanstack/react-query";
import { CalendarCheck, ChevronLeft, ChevronRight, Clock, MapPin } from "lucide-react";
import { useState, type FormEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useParams } from "react-router";

import { Textarea } from "@/components/ui/textarea";
import { api, ApiError, errorText } from "../api";
import { useConfirm } from "../confirm";
import { Alert, Button, Card, Empty, LanguageSwitch, Loading, Logo, Select, TextField, textareaClass } from "../ui";
import type { Booked, ManagedBooking, PublicType } from "./api";
import { browserZone, dayLabel, groupByDay, timeIn, whenIn } from "./model";

const DAY = 24 * 60 * 60 * 1000;
const zones = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [];

function Frame({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  return (
    <main className="mx-auto flex min-h-full max-w-3xl flex-col gap-6 p-6 sm:p-10">
      <header className="flex items-center gap-3">
        <Logo className="size-8" />
        <span className="flex-1 text-lg font-bold">{t("booking.public.title")}</span>
        <LanguageSwitch />
      </header>
      {children}
    </main>
  );
}

function About({ type }: { type: PublicType }) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col gap-2">
      <p className="text-sm text-text2">{type.owner_name}</p>
      <h1 className="text-2xl font-bold tracking-tight">{type.name}</h1>
      <p className="flex items-center gap-2 text-sm text-text2">
        <Clock className="size-4" aria-hidden="true" />
        {t("booking.types.minutes", { count: type.duration })}
      </p>
      {type.location && (
        <p className="flex items-center gap-2 text-sm text-text2">
          <MapPin className="size-4" aria-hidden="true" />
          {type.location}
        </p>
      )}
      {type.description && <p className="whitespace-pre-line text-sm">{type.description}</p>}
    </div>
  );
}

function ZonePicker({ zone, onChange }: { zone: string; onChange: (z: string) => void }) {
  const { t } = useTranslation();
  return (
    <label className="flex flex-wrap items-center gap-2 text-sm text-text2">
      {t("booking.public.zone")}
      <Select aria-label={t("booking.public.zone")} value={zone} onChange={(e) => onChange(e.target.value)} className="h-8 max-w-[240px]">
        {(zones.includes(zone) ? zones : [zone, ...zones]).map((z) => (
          <option key={z} value={z}>
            {z}
          </option>
        ))}
      </Select>
    </label>
  );
}

/** Free times a week at a time, in the visitor's zone. */
function SlotPicker({ type, zone, token, onPick }: { type: PublicType; zone: string; token?: string; onPick: (iso: string) => void }) {
  const { t, i18n } = useTranslation();
  const [start] = useState(() => Math.floor(Date.now() / 60000) * 60000);
  const [week, setWeek] = useState(0);
  const from = new Date(start + week * 7 * DAY);
  const to = new Date(from.getTime() + 7 * DAY);
  const q = new URLSearchParams({ from: from.toISOString().replace(".000", ""), to: to.toISOString().replace(".000", "") });
  if (token) q.set("token", token);
  const slots = useQuery({
    queryKey: ["booking-slots", type.page, type.slug, q.toString()],
    queryFn: () => api<{ slots: string[] }>("GET", `/public/booking/${encodeURIComponent(type.page)}/${encodeURIComponent(type.slug)}/slots?${q.toString()}`),
    placeholderData: (prev) => prev,
  });
  const lastWeek = (week + 1) * 7 >= type.max_days_ahead;
  const days = groupByDay(slots.data?.slots ?? [], zone);
  const lang = i18n.resolvedLanguage;
  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-2">
        <Button variant="secondary" size="sm" disabled={week === 0} onClick={() => setWeek(week - 1)} aria-label={t("booking.public.earlier")}>
          <ChevronLeft className="size-4" aria-hidden="true" />
        </Button>
        <span className="text-sm font-medium">
          {dayLabel(`${from.toISOString().slice(0, 10)}`, lang)} – {dayLabel(new Date(to.getTime() - DAY).toISOString().slice(0, 10), lang)}
        </span>
        <Button variant="secondary" size="sm" disabled={lastWeek} onClick={() => setWeek(week + 1)} aria-label={t("booking.public.later")}>
          <ChevronRight className="size-4" aria-hidden="true" />
        </Button>
      </div>
      {slots.isPending ? (
        <Loading />
      ) : slots.isError ? (
        <Alert>{errorText(t, slots.error)}</Alert>
      ) : days.length === 0 ? (
        <Empty>{t("booking.public.noTimes")}</Empty>
      ) : (
        <div className="flex flex-col gap-4">
          {days.map((d) => (
            <section key={d.day}>
              <h3 className="mb-2 text-sm font-semibold">{dayLabel(d.day, lang)}</h3>
              <div className="flex flex-wrap gap-2">
                {d.slots.map((s) => (
                  <Button key={s} variant="secondary" size="sm" onClick={() => onPick(s)}>
                    {timeIn(s, zone, lang)}
                  </Button>
                ))}
              </div>
            </section>
          ))}
        </div>
      )}
    </div>
  );
}

/** The public page people book from: /book/<page>/<type>. */
export function BookingPage() {
  const { t, i18n } = useTranslation();
  const { page = "", type: slug = "" } = useParams();
  const [zone, setZone] = useState(browserZone);
  const [picked, setPicked] = useState<string | null>(null);
  const [form, setForm] = useState({ name: "", email: "", website: "" });
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const info = useQuery({
    queryKey: ["booking-page", page, slug],
    retry: false,
    queryFn: () => api<PublicType>("GET", `/public/booking/${encodeURIComponent(page)}/${encodeURIComponent(slug)}`),
  });
  const book = useMutation({
    mutationFn: () =>
      api<Booked>("POST", `/public/booking/${encodeURIComponent(page)}/${encodeURIComponent(slug)}`, {
        start: picked,
        name: form.name,
        email: form.email,
        time_zone: zone,
        answers,
        form_token: info.data?.form_token ?? "",
        website: form.website,
      }),
  });
  const lang = i18n.resolvedLanguage;
  const gone = info.error instanceof ApiError && info.error.status === 404;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    book.mutate();
  };

  if (info.isPending) return <Frame>{<Loading />}</Frame>;
  if (gone) return <Frame>{<Card className="p-6">{<Empty>{t("booking.public.gone")}</Empty>}</Card>}</Frame>;
  if (info.isError) return <Frame>{<Alert>{errorText(t, info.error)}</Alert>}</Frame>;
  const type = info.data;

  if (book.isSuccess) {
    const b = book.data;
    return (
      <Frame>
        <Card className="flex flex-col gap-4 p-6">
          <p className="flex items-center gap-2 text-lg font-semibold">
            <CalendarCheck className="size-5 text-success" aria-hidden="true" />
            {t("booking.public.booked")}
          </p>
          <p className="text-sm">
            {type.name} · {type.owner_name}
          </p>
          <p className="text-sm font-medium">{whenIn(b.start, zone, lang)}</p>
          <p className="text-sm text-text2">{t("booking.public.bookedSent", { email: form.email })}</p>
          <p className="text-sm">
            <a href={b.manage_url} className="text-sail hover:underline">
              {t("booking.public.manageLink")}
            </a>
          </p>
        </Card>
      </Frame>
    );
  }

  return (
    <Frame>
      <Card className="grid gap-8 p-6 md:grid-cols-[1fr_1.4fr]">
        <About type={type} />
        <div className="flex flex-col gap-4">
          <ZonePicker zone={zone} onChange={setZone} />
          {!picked ? (
            <SlotPicker type={type} zone={zone} onPick={setPicked} />
          ) : (
            <form className="flex flex-col gap-4" onSubmit={submit}>
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-surface-muted px-3 py-2 text-sm">
                <span className="font-medium">{whenIn(picked, zone, lang)}</span>
                <Button variant="ghost" size="sm" onClick={() => setPicked(null)}>
                  {t("booking.public.change")}
                </Button>
              </div>
              <TextField label={t("common.name")} required maxLength={200} autoComplete="name" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
              <TextField
                label={t("common.email")}
                type="email"
                required
                maxLength={254}
                autoComplete="email"
                value={form.email}
                onChange={(e) => setForm({ ...form, email: e.target.value })}
              />
              {type.questions.map((q) =>
                q.multiline ? (
                  <label key={q.id} className="flex flex-col gap-1.5 text-[13px] font-medium">
                    {q.label}
                    <Textarea
                      className={textareaClass}
                      rows={3}
                      required={q.required}
                      maxLength={2000}
                      value={answers[q.id] ?? ""}
                      onChange={(e) => setAnswers({ ...answers, [q.id]: e.target.value })}
                    />
                  </label>
                ) : (
                  <TextField
                    key={q.id}
                    label={q.label}
                    required={q.required}
                    maxLength={2000}
                    value={answers[q.id] ?? ""}
                    onChange={(e) => setAnswers({ ...answers, [q.id]: e.target.value })}
                  />
                ),
              )}
              {/* Left empty by people, who never see it; bots fill it in. */}
              <div aria-hidden="true" className="absolute -left-[9999px] h-px w-px overflow-hidden">
                <label>
                  {t("booking.public.honeypot")}
                  <input tabIndex={-1} autoComplete="off" value={form.website} onChange={(e) => setForm({ ...form, website: e.target.value })} />
                </label>
              </div>
              {book.isError && <Alert>{errorText(t, book.error)}</Alert>}
              <div>
                <Button type="submit" busy={book.isPending}>
                  {t("booking.public.confirm")}
                </Button>
              </div>
            </form>
          )}
        </div>
      </Card>
    </Frame>
  );
}

/** A booking opened from its private link: /book/manage/<token>. */
export function ManageBooking() {
  const { t, i18n } = useTranslation();
  const { token = "" } = useParams();
  const confirm = useConfirm();
  const [zone, setZone] = useState<string | null>(null);
  const [moving, setMoving] = useState(false);
  const [picked, setPicked] = useState<string | null>(null);
  const path = `/public/bookings/${encodeURIComponent(token)}`;
  const b = useQuery({ queryKey: ["booking-manage", token], retry: false, queryFn: () => api<ManagedBooking>("GET", path) });
  const cancel = useMutation({ mutationFn: () => api("POST", `${path}/cancel`), onSuccess: () => b.refetch() });
  const move = useMutation({
    mutationFn: (start: string) => api<Booked>("POST", `${path}/reschedule`, { start }),
    onSuccess: () => {
      setMoving(false);
      setPicked(null);
      void b.refetch();
    },
  });
  const lang = i18n.resolvedLanguage;

  if (b.isPending) return <Frame>{<Loading />}</Frame>;
  if (b.error instanceof ApiError && b.error.status === 404) return <Frame>{<Card className="p-6">{<Empty>{t("booking.manage.gone")}</Empty>}</Card>}</Frame>;
  if (b.isError) return <Frame>{<Alert>{errorText(t, b.error)}</Alert>}</Frame>;
  const m = b.data;
  const z = zone ?? (m.time_zone || browserZone());
  const cancelled = m.status === "cancelled";

  return (
    <Frame>
      <Card className="grid gap-8 p-6 md:grid-cols-[1fr_1.4fr]">
        <About type={m.type} />
        <div className="flex flex-col gap-4">
          <ZonePicker zone={z} onChange={setZone} />
          <div className="rounded-xl bg-surface-muted px-4 py-3">
            <p className="text-xs text-text2">{cancelled ? t("booking.manage.wasAt") : t("booking.manage.at")}</p>
            <p className={cancelled ? "font-medium text-text2 line-through" : "font-medium"}>{whenIn(m.start, z, lang)}</p>
          </div>
          {cancelled && <Alert tone="info">{t("booking.manage.cancelled")}</Alert>}
          {move.isSuccess && !moving && <Alert tone="success">{t("booking.manage.moved")}</Alert>}
          {(cancel.isError || move.isError) && <Alert>{errorText(t, cancel.error ?? move.error)}</Alert>}
          {m.can_change && !moving && (
            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" onClick={() => setMoving(true)}>
                {t("booking.manage.reschedule")}
              </Button>
              <Button
                variant="danger"
                busy={cancel.isPending}
                onClick={() => {
                  void confirm(t("booking.manage.confirmCancel"), { action: t("booking.manage.cancel") }).then((ok) => ok && cancel.mutate());
                }}
              >
                {t("booking.manage.cancel")}
              </Button>
            </div>
          )}
          {moving &&
            (picked ? (
              <div className="flex flex-col gap-3">
                <p className="text-sm">{t("booking.manage.moveTo", { when: whenIn(picked, z, lang) })}</p>
                <div className="flex gap-2">
                  <Button busy={move.isPending} onClick={() => move.mutate(picked)}>
                    {t("booking.manage.confirmMove")}
                  </Button>
                  <Button variant="secondary" onClick={() => setPicked(null)}>
                    {t("booking.public.change")}
                  </Button>
                </div>
              </div>
            ) : (
              <>
                <SlotPicker type={m.type} zone={z} token={token} onPick={setPicked} />
                <div>
                  <Button variant="ghost" onClick={() => setMoving(false)}>
                    {t("common.cancel")}
                  </Button>
                </div>
              </>
            ))}
        </div>
      </Card>
    </Frame>
  );
}
