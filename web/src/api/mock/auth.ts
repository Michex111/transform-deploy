import { MOCK_SESSION_KEY } from "../mock-flag";
import { empty, json, route } from "./router";

// The sign-in pages in mock mode. There is one account: any name with any password signs in, except the password
// "wrong-password" (refused) and a name containing "unverified". An email token of "expired" is a dead link.
const A = "/api/v1/auth";
const refuse = (status: number, code: string, detail: string) =>
  new Response(JSON.stringify({ title: detail, status, detail, code }), { status, headers: { "Content-Type": "application/problem+json" } });
const field = <T>(body: unknown, name: string) => (body as Record<string, T>)[name]!;
const deadLink = () => refuse(400, "bad_link", "this link is invalid or has expired");

route("POST", `${A}/login`, ({ body }) => {
  if (field<string>(body, "password") === "wrong-password") return refuse(403, "bad_credentials", "incorrect email, username or password");
  if (field<string>(body, "login").includes("unverified")) return refuse(403, "email_not_verified", "confirm your email address first: open the link we sent you");
  localStorage.setItem(MOCK_SESSION_KEY, "1");
  return empty();
});
route("POST", `${A}/register`, ({ body }) => {
  if (field<string>(body, "username") === "taken") return refuse(409, "account_taken", "that username or email address is already in use");
  return json({ email_verified: !field<string>(body, "email").includes("unverified") }, 201);
});
route("POST", `${A}/verify-email`, ({ body }) => (field<string>(body, "token") === "expired" ? deadLink() : json({ username: "ada", already_verified: false })));
route("POST", `${A}/resend-verification`, () => new Response(null, { status: 202 }));
route("POST", `${A}/forgot-password`, () => new Response(null, { status: 202 }));
route("POST", `${A}/reset-password`, ({ body }) => (field<string>(body, "token") === "expired" ? deadLink() : json({ username: "ada" })));
