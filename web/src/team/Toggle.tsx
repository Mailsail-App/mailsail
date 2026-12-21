import { Checkbox } from "@/components/ui/checkbox";

/** A checkbox with a label and an optional explanation. */
export function Toggle({ checked, onChange, label, hint, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; hint?: string; disabled?: boolean }) {
  return (
    <label className="flex items-start gap-3 text-sm">
      <Checkbox checked={checked} disabled={disabled} onCheckedChange={(v) => onChange(v)} className="mt-0.5" />
      <span>
        <span className="font-medium">{label}</span>
        {hint && <span className="block text-[13px] text-text2">{hint}</span>}
      </span>
    </label>
  );
}
