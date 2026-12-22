import { post } from "./client";

/** The sign-in pages' requests. They need no session; the control plane forwards them to Transform ID. */
const at = <T = void>(path: string, body: object) => post<T>(`/api/v1/auth/${path}`, body);

export const authApi = {
  login: (login: string, password: string) => at("login", { login, password }),
  register: (a: { username: string; email: string; password: string; first_name?: string; last_name?: string }) => at<{ email_verified: boolean }>("register", a),
  verifyEmail: (token: string) => at<{ username: string; already_verified: boolean }>("verify-email", { token }),
  resendVerification: (email: string) => at("resend-verification", { email }),
  forgotPassword: (email: string) => at("forgot-password", { email }),
  resetPassword: (token: string, password: string) => at<{ username: string }>("reset-password", { token, password }),
};
