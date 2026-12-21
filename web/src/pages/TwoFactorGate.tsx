import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { api, type User } from "../api";
import { sessionKey } from "../session";
import { Alert, Button } from "../ui";
import { Passkeys, TwoStep } from "./account/Security";
import { AuthLayout } from "./SignIn";

/** Shown instead of the app while the workspace requires two-step sign-in and the user has not set it up. */
export function TwoFactorGate({ user }: { user: User }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  return (
    <AuthLayout>
      <h1 className="text-[28px] font-bold tracking-tight">{t("twoFactorGate.title")}</h1>
      <p className="mt-1.5 text-[15px] text-text2">{t("twoFactorGate.subtitle", { email: user.email })}</p>
      <div className="mt-6 flex flex-col gap-4">
        <Alert tone="info">{t("twoFactorGate.why")}</Alert>
        <TwoStep user={user} />
        <Passkeys />
        <Button size="lg" onClick={() => void client.invalidateQueries({ queryKey: sessionKey })}>
          {t("twoFactorGate.continue")}
        </Button>
        <Button variant="ghost" onClick={() => void api("POST", "/auth/logout").finally(() => window.location.assign("/sign-in"))}>
          {t("twoFactorGate.signOut")}
        </Button>
      </div>
    </AuthLayout>
  );
}
