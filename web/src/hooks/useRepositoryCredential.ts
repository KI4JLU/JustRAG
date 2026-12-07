import { useRef, useState } from 'react';

// Passwords live in the mounted input. Only the presence of a pending edit is shared with the footer.
export function useRepositoryCredential() {
    const username = useRef<HTMLInputElement>(null);
    const token = useRef<HTMLInputElement>(null);
    const [pending, setPending] = useState(false);
    const [remove, setRemove] = useState(false);
    function reset() {
        if (token.current) token.current.value = '';
        if (username.current) username.current.value = '';
        setPending(false);
        setRemove(false);
    }
    function take() {
        const value = token.current?.value;
        const login = username.current?.value.trim();
        const credential = remove ? { token: '' } : value ? { ...(login && { username: login }), token: value } : undefined;
        reset();
        return credential;
    }
    return { username, token, pending: pending || remove, setPending, remove, setRemove, take, reset };
}
