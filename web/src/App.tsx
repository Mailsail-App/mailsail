import { useTranslation } from "react-i18next";
import { Navigate, Route, Routes, useLocation } from "react-router";

import { errorText } from "./api";
import { BookingPage, ManageBooking } from "./booking/BookingPage";
import { CalendarPage } from "./calendar/CalendarPage";
import { DrivePage } from "./drive/DrivePage";
import { SharePage } from "./drive/SharePage";
import { ContactsPage } from "./contacts/ContactsPage";
import { ComposeProvider } from "./mail/Compose";
import { MailHome, MailPage } from "./mail/MailPage";
import { Security } from "./pages/account/Security";
import { Settings } from "./pages/account/Settings";
import { AdminLayout } from "./pages/admin/AdminLayout";
import { AuditLog } from "./pages/admin/AuditLog";
import { Compliance } from "./pages/admin/Compliance";
import { Groups } from "./pages/admin/Groups";
import { Rooms } from "./pages/admin/Rooms";
import { TwoFactorGate } from "./pages/TwoFactorGate";
import { SecurityPolicies } from "./pages/admin/SecurityPolicies";
import { SingleSignOn } from "./pages/admin/SingleSignOn";
import { Backups } from "./pages/admin/Backups";
import { DomainDetail } from "./pages/admin/DomainDetail";
import { Domains } from "./pages/admin/Domains";
import { MailboxDetail } from "./pages/admin/MailboxDetail";
import { Mailboxes } from "./pages/admin/Mailboxes";
import { Members } from "./pages/admin/Members";
import { Relays } from "./pages/admin/Relays";
import { Sending } from "./pages/admin/Sending";
import { AI } from "./pages/admin/AI";
import { Webhooks } from "./pages/admin/Webhooks";
import { Workspace } from "./pages/admin/Workspace";
import { ConfirmRecovery, ForgotPassword, ResetPassword } from "./pages/Recovery";
import { Setup } from "./pages/Setup";
import { Shell } from "./pages/Shell";
import { Authorize } from "./pages/Authorize";
import { SignIn } from "./pages/SignIn";
import { useSession } from "./session";
import { Alert, Button, Splash } from "./ui";

export function App() {
  const { t } = useTranslation();
  const session = useSession();
  const location = useLocation();

  if (session.isPending) return <Splash />;
  if (session.isError) {
    return (
      <main className="mx-auto flex max-w-md flex-col gap-4 p-8">
        <Alert>{errorText(t, session.error)}</Alert>
        <Button variant="secondary" onClick={() => void session.refetch()}>
          {t("common.retry")}
        </Button>
      </main>
    );
  }

  // Share links, booking pages and recovery links open for anyone, signed in or not.
  if (location.pathname.startsWith("/s/") || location.pathname.startsWith("/book/") || location.pathname === "/recovery/confirm" || location.pathname === "/reset")
    return (
      <Routes>
        <Route path="/s/:token" element={<SharePage />} />
        <Route path="/book/manage/:token" element={<ManageBooking />} />
        <Route path="/book/:page/:type" element={<BookingPage />} />
        <Route path="/recovery/confirm" element={<ConfirmRecovery />} />
        <Route path="/reset" element={<ResetPassword />} />
      </Routes>
    );

  const { setup_required: setupRequired, user } = session.data;
  // A fresh install shows the wizard and nothing else; the server redirects
  // page loads the same way.
  if (setupRequired) return location.pathname === "/setup" ? <Setup /> : <Navigate to="/setup" replace />;
  // An app asking for access; the page has people sign in itself, if needed.
  if (location.pathname === "/oauth/authorize") return <Authorize />;
  if (!user) {
    if (location.pathname === "/forgot") return <ForgotPassword />;
    return location.pathname === "/sign-in" ? <SignIn /> : <Navigate to="/sign-in" replace />;
  }

  // The workspace requires two-step sign-in: set it up before anything else.
  if (session.data.two_factor_required) return <TwoFactorGate user={user} />;

  // Signed in, adding another account to switch between.
  if (location.pathname === "/sign-in" && new URLSearchParams(location.search).has("add")) return <SignIn />;

  const isAdmin = user.role !== "member";
  const hosted = !!session.data.workspace?.hosted;
  return (
    <ComposeProvider>
      <Routes>
      <Route element={<Shell session={session.data} />}>
        <Route path="/mail" element={<MailHome />} />
        <Route path="/mail/:folder" element={<MailHome />} />
        <Route path="/mail/:folder/:threadId" element={<MailHome />} />
        <Route path="/mail/a/:accountId" element={<MailPage />} />
        <Route path="/mail/a/:accountId/:folder" element={<MailPage />} />
        <Route path="/mail/a/:accountId/:folder/:threadId" element={<MailPage />} />
        <Route path="/calendar" element={<CalendarPage />} />
        <Route path="/contacts" element={<ContactsPage />} />
        <Route path="/drive" element={<DrivePage />} />
        <Route path="/drive/f/:folderId" element={<DrivePage key="folder" />} />
        <Route path="/drive/trash" element={<DrivePage trash />} />
        <Route path="/drive/shared" element={<DrivePage key="shared" shared />} />
        <Route path="/settings" element={<Settings />} />
        <Route path="/account/security" element={<Security user={user} minLength={session.data.password_min_length} />} />
        {isAdmin && (
          <Route path="/admin" element={<AdminLayout hosted={hosted} />}>
            <Route index element={<Navigate to="domains" replace />} />
            <Route path="members" element={<Members me={user} minLength={session.data.password_min_length} />} />
            <Route path="domains" element={<Domains />} />
            <Route path="domains/:id" element={<DomainDetail />} />
            <Route path="mailboxes" element={<Mailboxes />} />
            <Route path="mailboxes/:id" element={<MailboxDetail />} />
            <Route path="relays" element={hosted ? <Navigate to="/admin/domains" replace /> : <Relays />} />
            <Route path="receiving" element={<Navigate to={hosted ? "/admin/domains" : "/admin/relays"} replace />} />
            <Route path="sending" element={<Sending />} />
            <Route path="workspace" element={<Workspace />} />
            <Route path="ai" element={<AI />} />
            <Route path="webhooks" element={<Webhooks />} />
            <Route path="backups" element={<Backups hosted={hosted} me={user} workspace={session.data.workspace?.name ?? ""} />} />
            <Route path="audit-log" element={<AuditLog />} />
            <Route path="groups" element={<Groups />} />
            <Route path="rooms" element={<Rooms />} />
            <Route path="security" element={<SecurityPolicies />} />
            <Route path="sso" element={<SingleSignOn />} />
            <Route path="compliance" element={<Compliance />} />
          </Route>
        )}
        <Route path="*" element={<Navigate to="/mail" replace />} />
      </Route>
      </Routes>
    </ComposeProvider>
  );
}
