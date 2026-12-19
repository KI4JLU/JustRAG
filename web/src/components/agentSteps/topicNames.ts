import { createContext } from 'react';

/**
 * A topic's name by id, for an agent chat's step list: a search row names the
 * topics it searched (Atlas#357). Null outside an agent chat.
 */
export const StepTopicNamesContext = createContext<((id: string) => string | undefined) | null>(null);
