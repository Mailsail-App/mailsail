import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { api } from "../api";
import { SelectField } from "../ui";
import { peopleKey, personLabel, type Person } from "../workspace";

/** Chooses someone in the workspace, leaving out those in `exclude`. */
export function PersonPicker({ value, onChange, exclude = [], label }: { value: string; onChange: (id: string) => void; exclude?: string[]; label: string }) {
  const { t } = useTranslation();
  const people = useQuery({ queryKey: peopleKey, queryFn: () => api<Person[]>("GET", "/people") });
  const choices = (people.data ?? []).filter((p) => !exclude.includes(p.id));
  return (
    <SelectField label={label} value={value} onChange={(e) => onChange(e.target.value)}>
      <option value="">{t("team.choosePerson")}</option>
      {choices.map((p) => (
        <option key={p.id} value={p.id}>
          {personLabel(p)}
        </option>
      ))}
    </SelectField>
  );
}
