import { NetworkProtocol } from "../contracts/domains";
import { ResourceLimits } from "../config/policies";
import i18n from "../i18n";
import { useTranslation, Trans } from "react-i18next";
import { Fieldset } from "../components/forms/Fieldset";
import { FormField } from "../components/forms/FormField";
import { EditableList } from "../components/forms/EditableList";
import { DataAmountField } from "../components/forms/DataAmountField";
import { CPUField } from "../components/forms/CPUField";
import { TextInput } from "../components/forms/TextInput";
import { Textarea } from "../components/forms/Textarea";
import { Button } from "../components/forms/Button";
import { Select } from "../components/forms/Select";
import { useLayoutEffect, useRef, useState } from "react";
import {
  requiresGrantReview,
  sparkAccessOptions,
  readSparkAccess,
  saveAccessGrants,
  type Role,
  type AccessUser,
} from "../api/access";
import { useGrantDraft } from "../hooks/useGrantDraft";
import { InlineMessage } from "../components/status/InlineMessage";
import { createSpark, updateSpark } from "../api/sparks";
import type { PortAllocation, Spark, SparkSettings } from "../api/sparks";
import { Wizard } from "../components/wizard/Wizard";
import { SparkReview } from "../components/sparks/SparkReview";
import { ContentState } from "../components/layout/ContentState";
import { Drawer } from "../components/layout/Drawer";
import { ToggleSwitch } from "../components/forms/ToggleSwitch";
import "./spark-drawer.css";
import { AccessGrantFields } from "../components/forms/AccessGrantFields";
import { AccessGrantLabel } from "../components/forms/AccessGrantLabel";

interface SparkDrawerProps {
  spark: Spark | null;
  onClose: () => void;
  onSaved: (spark: Spark) => void;
}

export function SparkDrawer({ spark, onClose, onSaved }: SparkDrawerProps) {
  const { t } = useTranslation();
  const submittingRef = useRef(false);
  const [created, setCreated] = useState<Spark | null>(null);
  const [roles, setRoles] = useState<Role[]>([]);
  const [users, setUsers] = useState<AccessUser[]>([]);
  const { grants, removedGrants, resetGrants, changeGrants, onGrantSaved } =
    useGrantDraft();
  const [rolesLoading, setRolesLoading] = useState(true);
  const [accessSignal, setAccessSignal] = useState<AbortSignal>();
  const [rolesError, setRolesError] = useState<string | null>(null);
  // Creating a Spark must not reset the in-flight draft. Only a deliberate
  // reload switches from creation options to the persisted Spark.
  const [rolesAttempt, setRolesAttempt] = useState<{
    id: string | undefined;
  }>();
  const accessID = spark?.id ?? rolesAttempt?.id;
  useLayoutEffect(() => {
    const controller = new AbortController();
    void (
      accessID
        ? readSparkAccess(accessID, controller.signal)
        : sparkAccessOptions(controller.signal)
    )
      .then((access) => {
        if (controller.signal.aborted) return;
        setAccessSignal(controller.signal);
        setRoles(access.subject_roles);
        setUsers(access.subject_users);
        resetGrants(access.grants);
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted)
          setRolesError(
            cause instanceof Error
              ? cause.message
              : i18n.t("sparkDrawer.unableToLoadServerCreationAccess"),
          );
      })
      .finally(() => {
        if (!controller.signal.aborted) setRolesLoading(false);
      });
    return () => controller.abort();
  }, [accessID, rolesAttempt, resetGrants]);
  const [name, setName] = useState(spark?.name ?? "");
  const [description, setDescription] = useState(spark?.description ?? "");
  const [disabled, setDisabled] = useState(spark?.disabled ?? false);
  const [settings, setSettings] = useState<SparkSettings>(() => ({
    game_address: spark?.game_address ?? "",
    cpu_limit: spark?.cpu_limit ?? 0,
    memory_mb: spark?.memory_mb ?? 0,
    disk_mb: spark?.disk_mb ?? 0,
    port_allocations: spark?.port_allocations ?? [],
  }));
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  function changeAllocation(index: number, fields: Partial<PortAllocation>) {
    setSettings({
      ...settings,
      port_allocations: settings.port_allocations.map((entry, i) =>
        i === index ? { ...entry, ...fields } : entry,
      ),
    });
  }

  async function submit() {
    if (submittingRef.current) return;
    if (rolesLoading || rolesError || !accessSignal) {
      setError(
        rolesError ?? i18n.t("sparkDrawer.waitForServerCreationAccessToLoad"),
      );
      return;
    }
    submittingRef.current = true;
    setSubmitting(true);
    setError(null);
    let saved = false;
    try {
      accessSignal.throwIfAborted();
      const existing = spark ?? created;
      const input = { name: name.trim(), description, disabled, ...settings };
      const result = existing
        ? await updateSpark(existing.id, input)
        : await createSpark(input);
      saved = true;
      if (!spark) setCreated(result);
      await saveAccessGrants(
        `/api/v1/sparks/${encodeURIComponent(result.id)}/access`,
        grants,
        removedGrants,
        accessSignal,
        onGrantSaved,
      );
      accessSignal.throwIfAborted();
      onSaved(result);
      onClose();
    } catch (cause) {
      if (accessSignal.aborted) return;
      let detail =
        cause instanceof Error
          ? cause.message
          : i18n.t("sparkDrawer.unableToAddTheSpark");
      if (requiresGrantReview(cause)) {
        detail = i18n.t("accessGrantFields.reviewChanges");
        resetGrants([]);
        setAccessSignal(undefined);
        setRolesError(detail);
      }
      setError(
        saved
          ? i18n.t(
              "sparkDrawer.sparkSavedButServerCreationAccessCouldNotBeSaved",
              { causeInstanceofError: detail },
            )
          : detail,
      );
    } finally {
      submittingRef.current = false;
      setSubmitting(false);
    }
  }

  return (
    <Wizard
      allowAllSteps={spark !== null}
      busy={submitting}
      error={error}
      finishLabel={spark ? t("common.saveChanges") : t("sparkDrawer.addSpark")}
      onFinish={submit}
      steps={[
        {
          id: "basics",
          title: t("sparkDrawer.general"),
          validate: () =>
            name.trim() === "" ? i18n.t("sparkDrawer.enterASparkName") : null,
          content: (
            <div className="form-stack page-inset">
              <FormField
                label={t("common.name")}
                description={t(
                  "sparkDrawer.runTheSparkAgentOnThisHostOrAnotherMachine",
                )}
              >
                <TextInput
                  id="spark-name"
                  name="name"
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                  required
                  maxLength={ResourceLimits.NameLength}
                  placeholder={t("sparkDrawer.eGHomeServer")}
                  autoComplete="off"
                />
              </FormField>
              <FormField
                label={
                  <>
                    <Trans
                      i18nKey="sparkDrawer.description"
                      t={t}
                      components={{
                        span: (
                          <span className="field-help">
                            {t("sparkDrawer.optional")}
                          </span>
                        ),
                      }}
                    />
                  </>
                }
              >
                <Textarea
                  id="spark-description"
                  name="description"
                  value={description}
                  onChange={(event) => setDescription(event.target.value)}
                  maxLength={ResourceLimits.DescriptionLength}
                  placeholder={t("common.descriptionPlaceholder")}
                />
              </FormField>
              <FormField label={t("common.enabled")}>
                <ToggleSwitch
                  id="spark-enabled"
                  aria-label={t("common.enabled")}
                  checked={!disabled}
                  onChange={(event) => setDisabled(!event.target.checked)}
                />
              </FormField>
              <p className="field-help">
                {t("sparkDrawer.allowThisSparkToHostGameServers")}
              </p>
            </div>
          ),
        },
        {
          id: "resources",
          title: t("sparkDrawer.resourcesNetworking"),
          content: (
            <div className="spark-settings form-stack page-inset">
              <h3>{t("sparkDrawer.resourceLimits")}</h3>
              <p className="field-help">
                {t("sparkDrawer.capacityAvailableForGameServersSetALimitTo0")}
              </p>
              <div className="form-grid">
                <FormField label={t("sparkDrawer.cpuCores")}>
                  <CPUField
                    id="spark-cpu"
                    min={0}
                    value={settings.cpu_limit}
                    onValueChange={(cpuLimit) =>
                      setSettings({ ...settings, cpu_limit: cpuLimit })
                    }
                  />
                </FormField>
                <FormField label={t("common.memory")}>
                  <DataAmountField
                    id="spark-memory"
                    allowedUnits={["MiB", "GiB"]}
                    unitLabel={t("common.memoryUnit")}
                    min={0}
                    max={Number.MAX_SAFE_INTEGER}
                    value={settings.memory_mb}
                    onValueChange={(memoryMB) =>
                      setSettings({ ...settings, memory_mb: memoryMB })
                    }
                  />
                </FormField>
                <FormField label={t("common.disk")}>
                  <DataAmountField
                    id="spark-disk"
                    unitLabel={t("common.diskUnit")}
                    min={0}
                    max={Number.MAX_SAFE_INTEGER}
                    value={settings.disk_mb}
                    onValueChange={(diskMB) =>
                      setSettings({ ...settings, disk_mb: diskMB })
                    }
                  />
                </FormField>
              </div>
              <h3>{t("sparkDrawer.network")}</h3>
              <FormField
                label={
                  <>
                    <Trans
                      i18nKey="sparkDrawer.gameAddress"
                      t={t}
                      components={{
                        span: (
                          <span className="field-help">
                            {t("sparkDrawer.optional")}
                          </span>
                        ),
                      }}
                    />
                  </>
                }
              >
                <TextInput
                  id="spark-address"
                  value={settings.game_address}
                  maxLength={253}
                  placeholder={t("sparkDrawer.gamesExampleComOrAnIP")}
                  onChange={(event) =>
                    setSettings({
                      ...settings,
                      game_address: event.target.value,
                    })
                  }
                  aria-describedby="game-address-help"
                />
              </FormField>
              <p id="game-address-help" className="field-help">
                {t("sparkDrawer.theAddressPlayersUseToReachGameServersEnterAn")}
              </p>
              <h3>{t("sparkDrawer.portAllocations")}</h3>
              <p className="field-help">
                {t("sparkDrawer.gamePortsAvailableOnThisSparkUseTheSameStart")}
              </p>
              <EditableList
                items={settings.port_allocations}
                rowLabel={(index) => `${t("sparkDrawer.range")} ${index + 1}`}
                removeLabel={(index) =>
                  t("sparkDrawer.removeRange", { index1: index + 1 })
                }
                addLabel={t("sparkDrawer.addPortRange")}
                onRemove={(index) =>
                  setSettings({
                    ...settings,
                    port_allocations: settings.port_allocations.filter(
                      (_, i) => i !== index,
                    ),
                  })
                }
                onAdd={() =>
                  setSettings({
                    ...settings,
                    port_allocations: [
                      ...settings.port_allocations,
                      {
                        bind_ip: "0.0.0.0",
                        start: 25565,
                        end: 25565,
                        protocol: NetworkProtocol.TCP,
                      },
                    ],
                  })
                }
              >
                {(allocation, index) => (
                  <>
                    <FormField label={i18n.t("sparkDrawer.bindIP")}>
                      <TextInput
                        id={`allocation-ip-${index}`}
                        required
                        value={allocation.bind_ip}
                        onChange={(event) =>
                          changeAllocation(index, {
                            bind_ip: event.target.value,
                          })
                        }
                        placeholder="0.0.0.0"
                      />
                    </FormField>
                    <FormField label={i18n.t("sparkDrawer.startPort")}>
                      <TextInput
                        id={`allocation-start-${index}`}
                        type="number"
                        min={1}
                        max={ResourceLimits.MaxPort}
                        step={1}
                        required
                        value={
                          Number.isNaN(allocation.start) ? "" : allocation.start
                        }
                        onChange={(event) =>
                          changeAllocation(index, {
                            start: event.target.valueAsNumber,
                          })
                        }
                      />
                    </FormField>
                    <FormField label={i18n.t("sparkDrawer.endPort")}>
                      <TextInput
                        id={`allocation-end-${index}`}
                        type="number"
                        min={allocation.start}
                        max={ResourceLimits.MaxPort}
                        step={1}
                        required
                        value={
                          Number.isNaN(allocation.end) ? "" : allocation.end
                        }
                        onChange={(event) =>
                          changeAllocation(index, {
                            end: event.target.valueAsNumber,
                          })
                        }
                      />
                    </FormField>
                    <FormField label={i18n.t("sparkDrawer.protocol")}>
                      <Select
                        id={`allocation-protocol-${index}`}
                        value={allocation.protocol}
                        onValueChange={(selectedValue) =>
                          changeAllocation(index, {
                            protocol: selectedValue,
                          })
                        }
                      >
                        <option value="tcp">{i18n.t("sparkDrawer.tcp")}</option>
                        <option value="udp">{i18n.t("sparkDrawer.udp")}</option>
                      </Select>
                    </FormField>
                  </>
                )}
              </EditableList>
            </div>
          ),
        },
        {
          id: "access",
          title: t("sparkDrawer.access"),
          validate: () =>
            rolesLoading
              ? i18n.t("sparkDrawer.waitForServerCreationAccessToLoad")
              : rolesError,
          content: (
            <Fieldset className="form-stack page-inset">
              <legend>{t("sparkDrawer.serverCreationAccess")}</legend>
              <p className="field-help">
                {t("sparkDrawer.chooseWhichUsersOrRolesCanCreateServersOnThis")}
              </p>
              {rolesLoading ? (
                <ContentState
                  loading
                  compact
                  loadingLabel={t("sparkDrawer.loadingRoles")}
                />
              ) : rolesError ? (
                <>
                  <InlineMessage>{rolesError}</InlineMessage>
                  <Button
                    type="button"
                    onClick={() => {
                      setRolesLoading(true);
                      setRolesError(null);
                      setError(null);
                      setRolesAttempt({ id: created?.id });
                    }}
                  >
                    {t("sparkDrawer.retry")}
                  </Button>
                </>
              ) : (
                <AccessGrantFields
                  users={users}
                  grants={grants}
                  subjectRoles={roles}
                  accessRoles={[
                    { id: 2, name: t("sparkDrawer.createServers") },
                  ]}
                  onChange={changeGrants}
                />
              )}
              <p className="field-help">
                {t(
                  "sparkDrawer.thisDoesNotGrantSparkManagementAccessRemovingAccessDoes",
                )}
              </p>
            </Fieldset>
          ),
        },
        {
          id: "review",
          title: t("common.review"),
          content: (
            <SparkReview
              name={name}
              description={description}
              disabled={disabled}
              settings={settings}
              serverCreationRoles={
                <>
                  <Trans
                    i18nKey="sparkDrawer.administrators"
                    t={t}
                    components={{
                      grantsMapGrant: (
                        <>
                          {grants.map((grant) => (
                            <span
                              key={
                                grant.user_id !== null
                                  ? `user:${grant.user_id}`
                                  : `role:${grant.role_id}`
                              }
                            >
                              ,{" "}
                              <AccessGrantLabel
                                grant={grant}
                                showAccessRole={false}
                              />
                            </span>
                          ))}
                        </>
                      ),
                    }}
                  />
                </>
              }
            />
          ),
        },
      ]}
    >
      {(content, actions) => (
        <Drawer
          title={
            spark
              ? i18n.t("sparkDrawer.editSpark")
              : i18n.t("sparkDrawer.addSpark")
          }
          description={
            spark
              ? i18n.t(
                  "sparkDrawer.manageThisNodeSCapacityNetworkAndAvailability",
                )
              : i18n.t("sparkDrawer.registerANodeToHostYourGameServers")
          }
          busy={submitting}
          onClose={onClose}
          footerLeft={
            <Button
              type="button"

              disabled={submitting}
              onClick={onClose}
            >
              {i18n.t("common.cancel")}
            </Button>
          }
          footerRight={actions}
        >
          {content}
        </Drawer>
      )}
    </Wizard>
  );
}
