/**
 * The key of the confirmation mail's link: `/notifications?settings=profile#verifyEmail=<token>`.
 * In the fragment, not the query, so the token never reaches a proxy's logs.
 */
export const VERIFY_EMAIL_PARAM = 'verifyEmail';

/** The token of a confirmation link the page was opened with, or null. */
export function verifyEmailToken(hash: string = window.location.hash): string | null {
  return new URLSearchParams(hash.replace(/^#/, '')).get(VERIFY_EMAIL_PARAM) || null;
}
