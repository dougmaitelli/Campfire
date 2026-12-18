import type { RenderedIntegrationCard } from "../../api/integrations";
import "../servers/integration-card-preview.css";

export function IntegrationCardEmbeds({
  preview,
  discordAppearance = false,
}: {
  preview: RenderedIntegrationCard;
  discordAppearance?: boolean;
}) {
  return (
    <>
      {preview.embeds.map((embed, index) => (
        <div
          className="integration-server-card"
          data-discord-embed={discordAppearance || undefined}
          key={index}
          style={
            discordAppearance && embed.color !== undefined
              ? {
                  borderLeftColor: `#${embed.color.toString(16).padStart(6, "0")}`,
                }
              : undefined
          }
        >
          <strong>{embed.title}</strong>
          <dl>
            {embed.fields.map((field, fieldIndex) => (
              <div
                key={fieldIndex}
                data-inline={field.inline ? true : undefined}
              >
                <dt>{field.name}</dt>
                <dd>{field.value}</dd>
              </div>
            ))}
          </dl>
          <span className="field-help">{embed.footer.text}</span>
        </div>
      ))}
    </>
  );
}
