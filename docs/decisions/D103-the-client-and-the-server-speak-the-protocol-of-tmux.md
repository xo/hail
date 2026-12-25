# D103. The client and the server speak the protocol of tmux

Status: Decided.

The maintainer accepted this on 2026-12-26.

On Unix, the port keeps the protocol of C tmux byte for byte: the frames of
imsg, version 8 of the protocol, and the terminal that the client passes to
the server through the socket. A client of the port then works with a server
of C tmux, and the other way round. That is a strong test of both halves.

Windows cannot pass an open terminal through a socket. There the client keeps
its console and sends bytes and sizes to the server in messages of its own.
Both ends name this form when they connect, and a peer on Unix never gets it.

## What was tested

- The header of imsg is four numbers of 32 bits. The messages hold numbers of
  a fixed size and texts. Gemini 3.1 Pro warned that the layout depends on the
  compiler. The source does not show that, and Gemini withdrew the point.
- On 2026-12-26, a throwaway client in Go talked to a server of C tmux on
  Linux on amd64. It ran `display-message`, attached with a terminal that it
  passed, got the first screen, and detached.
- On the same host, C tmux 3.8a worked as the client of the base, and the
  base as the client of 3.8a.

No other system was tested.
