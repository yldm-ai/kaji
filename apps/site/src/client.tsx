import { RouterProvider } from "@tanstack/react-router";
import { hydrateStart } from "@tanstack/react-start/client";
import { StrictMode, startTransition } from "react";
import { hydrateRoot } from "react-dom/client";

/**
 * Starts the prerendered page in the browser.
 *
 * Each deployment replaces the script files, so for a moment, or in a tab opened before it, a file of the page can be missing. The router would then show an error in place of the page. The prerendered page is complete and its links are ordinary ones, so it stays as it is, and a move to another page becomes a full load.
 */
async function start() {
  let missing = false;
  const onMissing = () => {
    missing = true;
  };
  window.addEventListener("vite:preloadError", onMissing);

  const router = await hydrateStart();
  if (missing) return;

  const leave = () => window.location.assign(router.latestLocation.href);
  window.addEventListener("vite:preloadError", () => {
    // Also sent for a link that is only pointed at. The visitor stays until they follow one.
    if (router.state.isLoading) leave();
  });
  router.subscribe("onBeforeLoad", ({ pathChanged }) => {
    if (missing && pathChanged) leave();
  });

  startTransition(() => {
    hydrateRoot(
      document,
      <StrictMode>
        <RouterProvider router={router} />
      </StrictMode>,
    );
  });
}

void start();
