import { useMutation, useQueryClient } from "@tanstack/react-query";
import { DoorOpen, Pencil, Plus, Trash2 } from "lucide-react";
import { useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";

import { api, errorText } from "../../api";
import { roomsKey, useRooms, type Room, type RoomInput } from "../../calendar/api";
import { useConfirm } from "../../confirm";
import { Alert, Button, Card, Chip, Empty, IconButton, Loading, Modal, PageHeader, TextField } from "../../ui";

/** Meeting rooms: inviting a room's address to an event books it. */
export function Rooms() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const confirm = useConfirm();
  const rooms = useRooms();
  const [editing, setEditing] = useState<Room | "new" | null>(null);
  const refresh = () => void client.invalidateQueries({ queryKey: roomsKey });
  const remove = useMutation({ mutationFn: (id: string) => api("DELETE", `/admin/rooms/${id}`), onSuccess: refresh });

  return (
    <>
      <PageHeader
        title={t("rooms.title")}
        description={t("rooms.description")}
        action={
          <Button onClick={() => setEditing("new")}>
            <Plus className="size-4" aria-hidden="true" />
            {t("rooms.add")}
          </Button>
        }
      />
      {remove.isError && <Alert>{errorText(t, remove.error)}</Alert>}
      <Card className="overflow-hidden rounded-3xl">
        {rooms.isPending ? (
          <Loading />
        ) : rooms.isError ? (
          <Empty>{errorText(t, rooms.error)}</Empty>
        ) : rooms.data.length === 0 ? (
          <Empty>{t("rooms.empty")}</Empty>
        ) : (
          <ul className="divide-y divide-line-subtle">
            {rooms.data.map((r) => (
              <li key={r.id} className="flex flex-wrap items-center gap-3 px-5 py-3.5">
                <DoorOpen className="size-5 shrink-0 text-text2" aria-hidden="true" />
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-center gap-2 text-sm font-semibold">
                    {r.name}
                    <Chip tone="info">{r.address}</Chip>
                  </p>
                  <p className="text-xs text-text2">
                    {[r.capacity > 0 ? t("rooms.seats", { count: r.capacity }) : "", r.location, r.description].filter(Boolean).join(" · ")}
                  </p>
                </div>
                <IconButton aria-label={`${t("common.edit")} ${r.name}`} title={t("common.edit")} onClick={() => setEditing(r)}>
                  <Pencil className="size-4" aria-hidden="true" />
                </IconButton>
                <IconButton
                  aria-label={`${t("common.delete")} ${r.name}`}
                  title={t("common.delete")}
                  className="hover:text-danger"
                  onClick={() => void confirm(t("rooms.confirmDelete", { name: r.name }), { action: t("common.delete") }).then((ok) => ok && remove.mutate(r.id))}
                >
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
              </li>
            ))}
          </ul>
        )}
      </Card>
      {editing && <RoomForm room={editing === "new" ? null : editing} onClose={() => setEditing(null)} onSaved={() => (refresh(), setEditing(null))} />}
    </>
  );
}

function RoomForm({ room, onClose, onSaved }: { room: Room | null; onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation();
  const [form, setForm] = useState<RoomInput>({
    name: room?.name ?? "",
    address: room?.address ?? "",
    capacity: room?.capacity ?? 0,
    location: room?.location ?? "",
    description: room?.description ?? "",
  });
  const set = (patch: Partial<RoomInput>) => setForm((f) => ({ ...f, ...patch }));
  const save = useMutation({
    mutationFn: () => (room ? api<Room>("PUT", `/admin/rooms/${room.id}`, form) : api<Room>("POST", "/admin/rooms", form)),
    onSuccess: onSaved,
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };

  return (
    <Modal title={room ? t("rooms.edit") : t("rooms.add")} onClose={onClose}>
      <form onSubmit={submit} className="flex flex-col gap-4">
        <TextField label={t("rooms.name")} value={form.name} onChange={(e) => set({ name: e.target.value })} required maxLength={200} autoFocus />
        <TextField label={t("rooms.address")} hint={t("rooms.addressHint")} type="email" value={form.address} onChange={(e) => set({ address: e.target.value })} required />
        <div className="grid grid-cols-2 gap-3">
          <TextField
            label={t("rooms.capacity")}
            type="number"
            min={0}
            max={100000}
            value={form.capacity || ""}
            onChange={(e) => set({ capacity: Number(e.target.value) || 0 })}
          />
          <TextField label={t("rooms.location")} value={form.location} onChange={(e) => set({ location: e.target.value })} maxLength={200} />
        </div>
        <TextField label={t("rooms.descriptionLabel")} value={form.description} onChange={(e) => set({ description: e.target.value })} maxLength={500} />
        {save.isError && <Alert>{errorText(t, save.error)}</Alert>}
        <div className="mt-2 flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" busy={save.isPending}>
            {t("common.save")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
