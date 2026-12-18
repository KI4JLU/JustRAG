import { buildApp } from './harness';

/** One production build for the whole `a11y` project; every scan file serves it. */
export default async function setup(): Promise<void> {
  await buildApp();
}
