import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useEffect } from "react";
import { MOCK, MOCK_SESSION_KEY } from "@/api/mock-flag";
import { GitHubMark, Logo } from "@/components/app/logo";
import { ThemeToggle } from "@/components/app/theme-toggle";
import { Button } from "@/components/ui/button";

/** Where the browser goes to sign in: the control plane's own OIDC and GitHub routes. */
export const authUrl = (provider: "identity" | "github", returnTo?: string) => {
  const base = provider === "github" ? "/auth/github/login" : "/auth/login";
  return returnTo ? `${base}?return_to=${encodeURIComponent(returnTo)}` : base;
};

/** What the control plane's `?github_error=<code>` means for the person who just came back from GitHub. */
export const GITHUB_ERRORS: Record<string, string> = {
  access_denied: "GitHub sign-in was cancelled or the account is disabled.",
  not_authorized: "That GitHub account isn't allowed to do this.",
  github_taken: "That GitHub account is already linked to another Transform user.",
  github_conflict: "Your account is already linked to a different GitHub account.",
  installation_taken: "That GitHub installation belongs to another organization.",
  install_pending: "The GitHub App install is waiting for an organization owner to approve it.",
  failed: "GitHub sign-in didn't complete. Try again, or continue with Transform ID.",
};

function AuthPage({ mode }: { mode: "login" | "signup" }) {
  const { return_to, github_error } = useSearch({ strict: false }) as { return_to?: string; github_error?: string };
  const navigate = useNavigate();
  const signup = mode === "signup";

  useEffect(() => {
    document.title = signup ? "Sign up · Transform" : "Log in · Transform";
  }, [signup]);

  // In mock mode there is no identity provider: pretend the redirect came back signed in.
  const go = (provider: "identity" | "github") => {
    if (MOCK) {
      localStorage.setItem(MOCK_SESSION_KEY, "1");
      void navigate({ to: return_to && return_to.startsWith("/") ? return_to : "/" });
      return;
    }
    location.assign(authUrl(provider, return_to));
  };

  return (
    <div className="relative flex min-h-screen flex-col items-center justify-center px-6">
      <div className="absolute right-4 top-4"><ThemeToggle /></div>
      <div className="w-full max-w-[360px]">
        <Logo size={32} className="mx-auto mb-8" />
        <h1 className="text-center text-2xl font-semibold leading-8 tracking-[var(--tracking-title)]">{signup ? "Create your Transform account" : "Log in to Transform"}</h1>
        <p className="mt-2 text-center text-muted">{signup ? "Deploy from a GitHub repo in minutes." : "Welcome back."}</p>
        {github_error && (
          <p role="alert" className="mt-6 rounded-md bg-red/10 p-3 text-red">
            {GITHUB_ERRORS[github_error] ?? GITHUB_ERRORS.failed}
          </p>
        )}
        <div className="mt-8 space-y-3">
          <Button size="lg" className="h-10 w-full" onClick={() => go("github")}>
            <GitHubMark /> Continue with GitHub
          </Button>
          <div className="flex items-center gap-3 text-xs text-faint">
            <span className="h-px flex-1 bg-line" /> or <span className="h-px flex-1 bg-line" />
          </div>
          <Button variant="primary" size="lg" className="h-10 w-full" onClick={() => go("identity")}>
            Continue with Transform ID
          </Button>
        </div>
        <p className="mt-6 text-center text-muted">
          {signup ? (
            <>Already have an account? <Link to="/login" search={{ return_to }} className="text-blue-text hover:underline">Log in</Link></>
          ) : (
            <>New to Transform? <Link to="/signup" search={{ return_to }} className="text-blue-text hover:underline">Sign up</Link></>
          )}
        </p>
        {signup && <p className="mt-8 text-center text-xs text-faint">Accounts are created by Transform ID, our sign-in service. Continue with either option to register.</p>}
        {MOCK && <p className="mt-8 text-center text-xs text-amber">Mock mode: no backend is called.</p>}
      </div>
    </div>
  );
}

export const LoginPage = () => <AuthPage mode="login" />;
export const SignupPage = () => <AuthPage mode="signup" />;
