import { button } from "../ui/Button";
import { PageLink } from "./PageLink";
import { useSite } from "./SiteContext";

export function NotFoundPage() {
  const { t } = useSite();
  return (
    <>
      {/* Any address can end up here, so no route could supply these. */}
      <title>{`${t.notFound.title} | Kaji`}</title>
      <meta name="robots" content="noindex" />
      <section className="wrap grid min-h-[60dvh] content-center justify-items-start gap-8 py-20">
        <h1 className="text-5xl font-semibold sm:text-7xl">{t.notFound.title}</h1>
        <PageLink page="/" className={button("primary")}>
          {t.notFound.home}
        </PageLink>
      </section>
    </>
  );
}
