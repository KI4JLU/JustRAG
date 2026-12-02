// Both chat-list endpoints report last activity, but a rename leaves that date
// alone. Order their reads separately, including requests that overlap.
let sequence = 0;
export const nextChatRead = () => ++sequence;
