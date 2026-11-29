/** The query parameter of the confirmation mail's link: `/notifications?verifyEmail=<token>`. */
export const VERIFY_EMAIL_PARAM = 'verifyEmail';

/** The token of a confirmation link the page was opened with, or null. */
export function verifyEmailToken(search: string = window.location.search): string | null {
  return new URLSearchParams(search).get(VERIFY_EMAIL_PARAM) || null;
}
