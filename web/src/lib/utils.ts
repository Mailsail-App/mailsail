import { clsx, type ClassValue } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";

// Mailsail's own radius tokens (index.css), so rounded-field and rounded-lg count as the same property.
const twMerge = extendTailwindMerge({
  extend: { theme: { radius: ["field", "button", "card"] } },
});

/** Joins class names, letting later Tailwind classes override earlier ones (shadcn/ui's helper). */
export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}
