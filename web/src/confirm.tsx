import { createContext, useCallback, useContext, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogFooter, AlertDialogTitle } from "@/components/ui/alert-dialog";

import { Button } from "./ui";

/** Asks the user to confirm a destructive step in an in-app dialog, instead of window.confirm. */
type Confirm = (message: string, options?: { action?: string }) => Promise<boolean>;

const ConfirmContext = createContext<Confirm | null>(null);

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const [ask, setAsk] = useState<{ message: string; action?: string } | null>(null);
  const settle = useRef<(ok: boolean) => void>(() => {});
  const confirm = useCallback<Confirm>((message, options) => {
    settle.current(false); // a question still open counts as cancelled
    setAsk({ message, action: options?.action });
    return new Promise((resolve) => (settle.current = resolve));
  }, []);
  const answer = (ok: boolean) => {
    settle.current(ok);
    settle.current = () => {};
    setAsk(null);
  };
  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <AlertDialog open={!!ask} onOpenChange={(open) => !open && answer(false)}>
        <AlertDialogContent className="rounded-card bg-card p-6 sm:max-w-md">
          <AlertDialogTitle className="text-[15px] font-semibold leading-snug">{ask?.message}</AlertDialogTitle>
          <AlertDialogFooter className="mx-0 mt-2 mb-0 flex-row justify-end gap-2 border-0 bg-transparent p-0">
            <AlertDialogCancel render={<Button variant="secondary" />}>{t("common.cancel")}</AlertDialogCancel>
            <Button variant="danger" onClick={() => answer(true)}>
              {ask?.action ?? t("common.delete")}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </ConfirmContext.Provider>
  );
}

export function useConfirm(): Confirm {
  const confirm = useContext(ConfirmContext);
  if (!confirm) throw new Error("useConfirm needs a ConfirmProvider");
  return confirm;
}
