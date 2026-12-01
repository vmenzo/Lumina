// Normally the service worker answers POST /share-target itself. This handler only runs when
// the worker isn't active yet (e.g. the very first launch); send the user into the app anyway.
// A relative Location avoids depending on the Host seen behind the reverse proxy.
export function POST() {
  return new Response(null, { status: 303, headers: { Location: '/gallery?shared=1' } });
}

export function GET() {
  return new Response(null, { status: 307, headers: { Location: '/gallery' } });
}
