import { createFileRoute } from "@tanstack/react-router";
import { PrivacyPage } from "../../components/privacy/PrivacyPage";
import { buildPageHeadFor } from "../../data/seo-head";

export const Route = createFileRoute("/{-$locale}/privacy")({
  head: ({ params, match }) => buildPageHeadFor("/privacy", params.locale, match.context.t),
  component: PrivacyPage,
});
