<script>
    import { onMount } from 'svelte';
    import { goto } from '$app/navigation';
    import { me } from '$lib/api.js';
    import { adminListUsers, adminStats, adminGetPlatformSettings, adminSavePlatformSettings, adminGetAgentPackage, adminUploadAgentPackage, adminGetSubscriptionPlans, adminSaveSubscriptionPlans, createControlPlaneBackup, adminHealth, adminAudit, adminListPlatformAdmins, adminAddPlatformAdmin, adminRemovePlatformAdmin } from '$lib/api.js';
    import { notify } from '$lib/stores.js';
    import Button from '$lib/components/Button.svelte';
    import Card from '$lib/components/Card.svelte';
    import { adminErrorMode, initializeAdminErrorMode } from '$lib/admin-error-mode.js';
    import { setPublicConfig } from '$lib/api.js';

    let loading = true;
    let adminError = null;
    function reportAdminError(title, res) {
        adminError = { title, message: res?.cause || res?.error || 'Причина не классифицирована сервером.', operation: res?.operation || '', status: res?.status ?? null, code: res?.code || '', requestId: res?.requestId || '', networkError: res?.networkError || '' };
        notify($adminErrorMode ? adminError.message : 'Операция не выполнена. Подробности диагностики скрыты выбранным режимом.', 'error');
    }
    let users = [];
    let stats = null;
    let page = 1;
    let total = 0;
    let userSearch = '';
    let userStatusFilter = 'all';
    let backupBusy = false;
    let backupResult = null;
    let adminRole = 'owner';
    let systemHealth = null;
    let systemHealthLoading = false;
    let auditEvents = [];
    let auditLoading = false;
    let platformAdmins = [];
    let platformAdminsLoading = false;
    let newAdminUserId = '';
    let newAdminRole = 'admin';
    let adminAccessSaving = false;
    $: isPlatformOwner = adminRole === 'owner';
    $: isReadOnlyAdmin = adminRole === 'auditor';
    $: filteredUsers = users;
    let activeTab = 'overview';
    let agentPackage = null;
    let agentPackageLoading = false;
    let agentPackageUploading = false;
    let agentPackageFile = null;
    let agentChecksumsFile = null;
    let platformLoading = false;
    let platformSaving = false;
    let subscriptionPlans = [];
    let subscriptionsLoading = false;
    let subscriptionsSaving = false;
    let platform = { public_url: '', cloudflare_oauth_client_id: '', cloudflare_oauth_token_auth_method: 'client_secret_post', cloudflare_oauth_secret_set: false, cloudflare_oauth_client_secret: '', clear_cloudflare_oauth_secret: false, callback_url: '', github_app_configured: false, github_app_id: '', github_app_slug: '', github_app_private_key_set: false, github_app_private_key: '', clear_github_app_private_key: false, registration_enabled: true, detailed_errors_enabled: true };

    // Загружаем статистику и пользователей.
    onMount(async () => {
        initializeAdminErrorMode();
        const session = await me();
        if (!session.ok || !session.data?.user?.is_admin) {
            goto('/overview');
            return;
        }
        adminRole = session.data.user.admin_role || 'admin';
        await loadAll();
        await loadAdminSystemData();
        if (adminRole === 'owner') await loadPlatformAdmins();
        await loadPlatformSettings();
        await loadAgentPackage();
        await loadSubscriptionPlans();
        loading = false;
    });

    async function loadAll() {
        const [statsRes, usersRes] = await Promise.all([
            adminStats(),
            adminListUsers(page, userSearch, userStatusFilter),
        ]);

        if (statsRes.ok) {
            stats = statsRes.data.stats;
        } else {
            reportAdminError('Не удалось загрузить статистику', statsRes);
        }

        if (usersRes.ok) {
            users = usersRes.data.users || [];
            total = usersRes.data.total || 0;
        } else {
            reportAdminError('Не удалось загрузить пользователей', usersRes);
        }
    }


    async function loadAgentPackage() {
        agentPackageLoading = true;
        const res = await adminGetAgentPackage();
        agentPackageLoading = false;
        if (!res.ok) { reportAdminError('Не удалось загрузить сведения о Agent-пакете', res); return; }
        agentPackage = res.data?.package || null;
    }

    async function uploadAgentPackage() {
        if (!agentPackageFile || !agentChecksumsFile || agentPackageUploading) return;
        agentPackageUploading = true;
        const res = await adminUploadAgentPackage(agentPackageFile, agentChecksumsFile);
        agentPackageUploading = false;
        if (!res.ok) { reportAdminError('Не удалось опубликовать Agent-пакет', res); return; }
        agentPackage = res.data?.package || null;
        agentPackageFile = null;
        agentChecksumsFile = null;
        const picker = document.getElementById('agent-package-file');
        const checksumPicker = document.getElementById('agent-checksums-file');
        if (picker) picker.value = '';
        if (checksumPicker) checksumPicker.value = '';
        notify('Yevqo Agent опубликован. Устройства смогут получить обновление с этого сервера.', 'success');
    }

    async function loadAdminSystemData() {
        systemHealthLoading = true;
        auditLoading = true;
        const [healthRes, auditRes] = await Promise.all([adminHealth(), adminAudit()]);
        systemHealthLoading = false;
        auditLoading = false;
        if (healthRes.ok) systemHealth = healthRes.data?.health || null;
        else reportAdminError('Не удалось получить состояние Control Plane', healthRes);
        if (auditRes.ok) auditEvents = auditRes.data?.events || [];
        else reportAdminError('Не удалось загрузить административный аудит', auditRes);
    }

    async function loadPlatformAdmins() {
        if (adminRole !== 'owner') return;
        platformAdminsLoading = true;
        const res = await adminListPlatformAdmins();
        platformAdminsLoading = false;
        if (!res.ok) { reportAdminError('Не удалось загрузить администраторов платформы', res); return; }
        platformAdmins = res.data?.admins || [];
    }

    async function addPlatformAdmin() {
        if (!isPlatformOwner || adminAccessSaving || !newAdminUserId.trim()) return;
        adminAccessSaving = true;
        const res = await adminAddPlatformAdmin(newAdminUserId, newAdminRole);
        adminAccessSaving = false;
        if (!res.ok) { reportAdminError('Не удалось назначить роль платформы', res); return; }
        newAdminUserId = '';
        await loadPlatformAdmins();
        notify('Права платформы обновлены', 'success');
    }

    async function removePlatformAdmin(userId) {
        if (!isPlatformOwner || adminAccessSaving) return;
        if (!confirm('Отозвать административный доступ у этого аккаунта?')) return;
        adminAccessSaving = true;
        const res = await adminRemovePlatformAdmin(userId);
        adminAccessSaving = false;
        if (!res.ok) { reportAdminError('Не удалось отозвать доступ', res); return; }
        await loadPlatformAdmins();
        notify('Административный доступ отозван', 'success');
    }

    async function createAdminBackup() {
        if (backupBusy) return;
        backupBusy = true;
        backupResult = null;
        const res = await createControlPlaneBackup();
        backupBusy = false;
        if (!res.ok) { reportAdminError('Не удалось создать резервную копию Control Plane', res); return; }
        backupResult = res.data || null;
        notify('Резервная копия Control Plane создана', 'success');
    }

    async function loadSubscriptionPlans() {
        subscriptionsLoading = true;
        const res = await adminGetSubscriptionPlans();
        subscriptionsLoading = false;
        if (!res.ok) { reportAdminError('Не удалось загрузить тарифы', res); return; }
        subscriptionPlans = (res.data?.plans || []).map(plan => ({ ...plan, price_input: (plan.price_cents / 100).toFixed(2) }));
    }

    async function saveSubscriptionPlans() {
        if (subscriptionsSaving) return;
        const plans = subscriptionPlans.map(plan => {
            const price = Number(plan.price_input);
            return { code: plan.code, price_cents: Number.isFinite(price) ? Math.round(price * 100) : -1, max_agents: -1, api_enabled: !!plan.api_enabled };
        });
        if (plans.some(plan => plan.price_cents < 0)) {
            notify('Проверь цену во всех тарифах', 'error');
            return;
        }
        subscriptionsSaving = true;
        const res = await adminSaveSubscriptionPlans(plans);
        subscriptionsSaving = false;
        if (!res.ok) { reportAdminError('Не удалось сохранить тарифы', res); return; }
        subscriptionPlans = (res.data?.plans || []).map(plan => ({ ...plan, price_input: (plan.price_cents / 100).toFixed(2) }));
        notify('Тарифы и ограничения сохранены', 'success');
    }

    async function loadPlatformSettings() {
        platformLoading = true;
        const res = await adminGetPlatformSettings();
        platformLoading = false;
        if (!res.ok) { reportAdminError('Не удалось загрузить настройки платформы', res); return; }
        platform = { ...platform, ...res.data, cloudflare_oauth_client_secret: '', clear_cloudflare_oauth_secret: false, github_app_private_key: '', clear_github_app_private_key: false };
    }

    async function savePlatformSettings() {
        if (platformSaving) return;
        platformSaving = true;
        const res = await adminSavePlatformSettings({
            public_url: platform.public_url,
            cloudflare_oauth_client_id: platform.cloudflare_oauth_client_id,
            cloudflare_oauth_client_secret: platform.cloudflare_oauth_client_secret,
            cloudflare_oauth_token_auth_method: platform.cloudflare_oauth_token_auth_method,
            clear_cloudflare_oauth_secret: !!platform.clear_cloudflare_oauth_secret,
            github_app_id: platform.github_app_id,
            github_app_slug: platform.github_app_slug,
            github_app_private_key: platform.github_app_private_key,
            clear_github_app_private_key: !!platform.clear_github_app_private_key,
            registration_enabled: !!platform.registration_enabled,
            detailed_errors_enabled: !!platform.detailed_errors_enabled
        });
        platformSaving = false;
        if (!res.ok) { reportAdminError('Не удалось сохранить настройки платформы', res); return; }
        platform = { ...platform, ...res.data, cloudflare_oauth_client_secret: '', clear_cloudflare_oauth_secret: false, github_app_private_key: '', clear_github_app_private_key: false };
        setPublicConfig(res.data);
        notify('Настройки платформы сохранены', 'success');
    }

    function openUser(user) {
        goto(`/admin/${user.id}`);
    }

    async function applyUserFilters() {
        page = 1;
        loading = true;
        await loadAll();
        loading = false;
    }

    async function changePage(delta) {
        const newPage = page + delta;
        if (newPage < 1) return;
        const maxPage = Math.ceil(total / 50);
        if (newPage > maxPage) return;

        page = newPage;
        loading = true;
        await loadAll();
        loading = false;
    }

    function statusLabel(status) {
        if (status === 'free') return 'Бесплатный';
        if (status === 'pro') return 'Pro';
        if (status === 'advanced') return 'Advanced';
        if (status === 'commercial') return 'Коммерческий';
        if (status === 'blocked') return 'Заблокирован';
        return status;
    }

    function statusClass(status) {
        if (status === 'pro' || status === 'advanced') return 'status-pro';
        if (status === 'commercial') return 'status-commercial';
        if (status === 'blocked') return 'status-blocked';
        return 'status-free';
    }
</script>

<div class="page-header">
    <div>
        <h1 class="page-title">Админка</h1>
        <p class="page-desc">Управление платформой, доступами и пользователями</p><Button on:click={async () => { loading = true; await loadAll(); loading = false; }}>Обновить данные</Button>
            <a class="export-link" href="/admin/api/users/export.csv">Экспорт CSV</a>
            <a class="export-link" href="/logs/system">Системные журналы ↗</a>
    </div>
</div>

{#if adminError}
    <section class="admin-error" role="alert">
        <div class="admin-error-heading"><strong>{adminError.title}</strong><button type="button" on:click={() => adminError = null} aria-label="Закрыть">×</button></div>
        <p>{$adminErrorMode ? adminError.message : 'Операция не выполнена. Подробности диагностики скрыты выбранным режимом.'}</p>
        {#if $adminErrorMode}
            <dl>{#if adminError.operation}<div><dt>Операция</dt><dd><code>{adminError.operation}</code></dd></div>{/if}{#if adminError.status !== null}<div><dt>HTTP</dt><dd>{adminError.status}</dd></div>{:else if adminError.networkError}<div><dt>Соединение</dt><dd>Нет HTTP-ответа</dd></div>{/if}{#if adminError.code}<div><dt>Код</dt><dd><code>{adminError.code}</code></dd></div>{/if}{#if adminError.requestId}<div><dt>ID диагностики</dt><dd><code>{adminError.requestId}</code></dd></div>{/if}{#if adminError.networkError}<div><dt>Сетевая причина</dt><dd>{adminError.networkError}</dd></div>{/if}</dl>
            <small>Секреты, токены и приватные данные не отображаются.</small>
        {/if}
    </section>
{/if}

{#if loading && !stats}
    <div class="empty">Загрузка...</div>
{:else}



    <div class="admin-tabs">
        <button class:active={activeTab === 'overview'} on:click={() => activeTab = 'overview'}>Обзор и пользователи</button>
        {#if !isReadOnlyAdmin}
            <button class:active={activeTab === 'settings'} on:click={() => activeTab = 'settings'}>Настройки платформы</button>
            <button class:active={activeTab === 'packages'} on:click={() => activeTab = 'packages'}>Agent-пакеты</button>
            <button class:active={activeTab === 'subscriptions'} on:click={() => activeTab = 'subscriptions'}>Подписки</button>
        {/if}
        <button class:active={activeTab === 'operations'} on:click={() => { activeTab = 'operations'; loadAdminSystemData(); }}>Система</button>
        <button class:active={activeTab === 'audit'} on:click={() => { activeTab = 'audit'; loadAdminSystemData(); }}>Аудит</button>
        {#if isPlatformOwner}
            <button class:active={activeTab === 'access'} on:click={() => { activeTab = 'access'; loadPlatformAdmins(); }}>Доступы</button>
        {/if}
    </div>
    {#if activeTab === 'packages'}
        <div class="platform-settings">
            <div class="section-header"><h2 class="section-title">Yevqo Agent · Android ARM64</h2><Button size="sm" on:click={loadAgentPackage} disabled={agentPackageLoading}>Обновить</Button></div>
            <Card>
                <h3>Опубликованная версия Agent</h3>
                {#if agentPackageLoading}
                    <p class="setting-help">Загрузка сведений…</p>
                {:else if agentPackage}
                    <p class="setting-help">Версия: <strong>{agentPackage.version}</strong></p>
                    <p class="setting-help">Файл: <code>{agentPackage.filename}</code></p>
                    <p class="setting-help">SHA-256: <code>{agentPackage.sha256}</code></p>
                    <p class="setting-help">Размер: {(agentPackage.size / 1024 / 1024).toFixed(2)} MiB · Опубликован: {new Date(agentPackage.published_at).toLocaleString()}</p>
                    <a href={agentPackage.download_url} target="_blank" rel="noreferrer">Скачать текущий Agent .deb</a>
                {:else}
                    <p class="setting-help">Пока ни одного Agent-пакета не опубликовано.</p>
                {/if}
            </Card>
            <Card>
                <h3>Загрузить новую версию</h3>
                <p class="setting-help">Принимается только Debian-пакет Yevqo Agent: Package <code>yevqo</code>, Architecture <code>aarch64</code>. Пакеты Yevqo All здесь не принимаются.</p>
                <label for="agent-package-file">Файл .deb</label>
                <input id="agent-package-file" type="file" accept=".deb,application/vnd.debian.binary-package" on:change={(event) => agentPackageFile = event.currentTarget.files?.[0] || null} />
                {#if agentPackageFile}<p class="setting-help">Выбран: {agentPackageFile.name} · {(agentPackageFile.size / 1024 / 1024).toFixed(2)} MiB</p>{/if}
                <label for="agent-checksums-file">Файл SHA256SUMS</label>
                <input id="agent-checksums-file" type="file" accept=".txt,.sum,*/*" on:change={(event) => agentChecksumsFile = event.currentTarget.files?.[0] || null} />
                {#if agentChecksumsFile}<p class="setting-help">Выбран: {agentChecksumsFile.name} · {(agentChecksumsFile.size / 1024).toFixed(1)} KiB</p>{/if}
                <p class="setting-help">Перед публикацией сервер сверит SHA-256 из SHA256SUMS с фактическим содержимым .deb. При несовпадении публикация будет отклонена.</p>
                <div class="setting-actions"><Button on:click={uploadAgentPackage} disabled={!agentPackageFile || !agentChecksumsFile || agentPackageUploading}>{agentPackageUploading ? 'Проверка и загрузка…' : 'Проверить и опубликовать Agent'}</Button></div>
            </Card>
        </div>
    {:else if activeTab === 'settings'}
        <div class="platform-settings">
            <div class="section-header"><h2 class="section-title">Основные параметры</h2><Button size="sm" on:click={loadPlatformSettings} disabled={platformLoading}>Обновить</Button></div>
            {#if platformLoading}<div class="empty">Загрузка настроек…</div>{:else}
                <Card>
                    <h3>Регистрация и диагностика</h3>
                    <label class="checkbox-line"><input type="checkbox" bind:checked={platform.registration_enabled} /> Разрешить регистрацию новых аккаунтов</label>
                    <p class="setting-help">Если выключить, новые аккаунты нельзя будет создать ни через форму, ни напрямую через API. Существующие аккаунты продолжат работать.</p>
                    <label class="checkbox-line"><input type="checkbox" bind:checked={platform.detailed_errors_enabled} /> Ошибки: Полная диагностика</label>
                    <p class="setting-help">{platform.detailed_errors_enabled ? 'Подробности ошибок включены на всём сайте.' : 'На всём сайте будут показываться обобщённые ошибки без технических подробностей.'} Секреты и токены не включаются в диагностику.</p>
                    <div class="setting-actions"><Button on:click={savePlatformSettings} disabled={platformSaving}>{platformSaving ? 'Сохранение…' : 'Сохранить настройки'}</Button></div>
                </Card>
                <Card>
                    <h3>Публичный адрес Yevqo</h3>
                    <p class="setting-help">Базовый HTTPS URL Control Plane. Используется для callback и внешних интеграций.</p>
                    <label>Public URL</label>
                    <input bind:value={platform.public_url} placeholder="https://app.yevqo.cc.cd" />
                    <label>Cloudflare OAuth callback URL</label>
                    <div class="callback-row"><code>{platform.public_url ? platform.public_url.replace(/\/+$/, '') + '/oauth/cloudflare/callback' : 'Сначала укажите Public URL'}</code><button on:click={() => navigator.clipboard.writeText(platform.public_url.replace(/\/+$/, '') + '/oauth/cloudflare/callback')}>Копировать</button></div>
                </Card>
                <Card>
                    <h3>Cloudflare OAuth</h3>
                    <p class="setting-help">Создайте OAuth Client в Cloudflare Dashboard → Manage Account → OAuth clients. Тип приложения: Server-side web app / backend service (Yevqo обменивает code на сервере и хранит Client Secret). Flow: Authorization Code. В Grant types ОБЯЗАТЕЛЬНО включите оба значения: authorization_code и refresh_token — без refresh_token Cloudflare не вернёт refresh_token, и Yevqo не сможет обновлять доступ автоматически. Response type: code. Token endpoint authentication должен совпадать с выбором ниже: client_secret_post или client_secret_basic (не none). PKCE для серверного клиента не требуется. Для авторизации пользователей вне твоего Cloudflare-аккаунта нужна Public visibility; она необратима и требует проверки домена Client URL. Private visibility подходит только участникам родительского Cloudflare-аккаунта. Добавьте callback URL выше и API scopes: zone.read, dns.write, argotunnel.read, argotunnel.write. Yevqo сам запрашивает offline_access в Authorization URL; Cloudflare добавляет этот протокольный scope в доступные клиенту scopes при включённых grant_types authorization_code + refresh_token и response_type code. Не делайте offline_access optional. Client Secret хранится зашифрованным и не возвращается в браузер.</p>
                    <label>OAuth Client ID</label>
                    <input bind:value={platform.cloudflare_oauth_client_id} placeholder="Cloudflare OAuth Client ID" autocomplete="off" />
                    <label>Token endpoint authentication</label>
                    <select bind:value={platform.cloudflare_oauth_token_auth_method}>
                        <option value="client_secret_post">client_secret_post</option>
                        <option value="client_secret_basic">client_secret_basic</option>
                    </select>
                    <label>OAuth Client Secret</label>
                    <input type="password" bind:value={platform.cloudflare_oauth_client_secret} placeholder={platform.cloudflare_oauth_secret_set ? 'Секрет уже сохранён — введите новый только для замены' : 'Вставьте Client Secret'} autocomplete="new-password" />
                    <div class="secret-state">{#if platform.cloudflare_oauth_secret_set}<span class="configured">Client Secret сохранён</span>{:else}<span>Client Secret ещё не задан</span>{/if}</div>
                    {#if platform.cloudflare_oauth_secret_set}
                        <label class="checkbox-line"><input type="checkbox" bind:checked={platform.clear_cloudflare_oauth_secret} /> Удалить сохранённый Client Secret</label>
                    {/if}
                    <div class="setting-actions"><Button on:click={savePlatformSettings} disabled={platformSaving}>{platformSaving ? 'Сохранение…' : 'Сохранить настройки'}</Button></div>
                </Card>
                <Card>
                    <h3>GitHub App</h3>
                    <p class="setting-help">Параметры используются для установки Yevqo в аккаунты GitHub. Private key шифруется на сервере и не возвращается в браузер. Переменные Termux остаются резервным источником.</p>
                    <label>GitHub App ID</label>
                    <input bind:value={platform.github_app_id} placeholder="Например, 5859351" inputmode="numeric" autocomplete="off" />
                    <label>GitHub App slug</label>
                    <input bind:value={platform.github_app_slug} placeholder="yevqo" autocomplete="off" />
                    <label>GitHub App private key (PEM)</label>
                    <textarea bind:value={platform.github_app_private_key} rows="6" placeholder={platform.github_app_private_key_set ? 'Ключ уже сохранён — вставьте новый только для замены' : '-----BEGIN RSA PRIVATE KEY-----'} spellcheck="false"></textarea>
                    <div class="secret-state">{#if platform.github_app_private_key_set}<span class="configured">Private key сохранён</span>{:else}<span>Private key ещё не задан</span>{/if}</div>
                    {#if platform.github_app_private_key_set}
                        <label class="checkbox-line"><input type="checkbox" bind:checked={platform.clear_github_app_private_key} /> Удалить сохранённый private key</label>
                    {/if}
                    <div class="setting-actions"><Button on:click={savePlatformSettings} disabled={platformSaving}>{platformSaving ? 'Сохранение…' : 'Сохранить настройки'}</Button></div>
                </Card>
            {/if}
        </div>
    {:else if activeTab === 'audit'}
        <div class="platform-settings admin-operations">
            <div class="section-header"><div><h2 class="section-title">Журнал административных действий</h2><p class="setting-help">Записываются изменения, запросы на изменение и отказы в доступе. Записи доступны только администраторам платформы.</p></div><Button size="sm" on:click={loadAdminSystemData} disabled={auditLoading}>Обновить</Button></div>
            <Card>
                {#if auditLoading}<p class="setting-help">Загрузка журнала…</p>
                {:else if auditEvents.length === 0}<p class="setting-help">Административных действий пока нет.</p>
                {:else}
                    <div class="admin-audit-list">
                        {#each auditEvents as event (event.id)}
                            <div class="admin-audit-row">
                                <div><strong>{event.action}</strong><small>{event.username || 'Удалённый аккаунт'} · {event.role}</small></div>
                                <div><span class:failed={event.outcome !== 'success'}>{event.outcome}</span><small>{event.status_code} · {event.ip || 'IP неизвестен'}</small></div>
                                <time>{new Date(event.created_at).toLocaleString()}</time>
                                <code>{event.request_id || '—'}</code>
                            </div>
                        {/each}
                    </div>
                {/if}
            </Card>
        </div>
    {:else if activeTab === 'access' && isPlatformOwner}
        <div class="platform-settings admin-operations">
            <div class="section-header"><div><h2 class="section-title">Администраторы платформы</h2><p class="setting-help">Добавляй только существующие аккаунты по их числовому ID. Owner — основной администратор, Admin — полный доступ, Auditor — только чтение.</p></div><Button size="sm" on:click={loadPlatformAdmins} disabled={platformAdminsLoading}>Обновить</Button></div>
            <Card>
                <h3>Выдать доступ</h3>
                <div class="admin-access-form">
                    <input type="number" min="1" bind:value={newAdminUserId} placeholder="ID существующего пользователя" />
                    <select bind:value={newAdminRole}><option value="admin">Admin · полный доступ</option><option value="auditor">Auditor · только чтение</option></select>
                    <Button on:click={addPlatformAdmin} disabled={!newAdminUserId.trim() || adminAccessSaving}>{adminAccessSaving ? 'Сохранение…' : 'Назначить роль'}</Button>
                </div>
            </Card>
            <Card>
                <h3>Назначенные роли</h3>
                {#if platformAdminsLoading}<p class="setting-help">Загрузка…</p>
                {:else}
                    <div class="admin-audit-list">
                        {#each platformAdmins as item (item.user_id)}
                            <div class="admin-audit-row">
                                <div><strong>{item.username}</strong><small>{item.email} · ID {item.user_id}</small></div>
                                <span class="admin-role-chip">{item.role}</span>
                                {#if item.role !== 'owner'}<Button size="sm" variant="danger" on:click={() => removePlatformAdmin(item.user_id)} disabled={adminAccessSaving}>Отозвать</Button>{:else}<small>Основной владелец</small>{/if}
                            </div>
                        {/each}
                    </div>
                {/if}
            </Card>
        </div>
    {:else if activeTab === 'operations'}
        <div class="platform-settings admin-operations">
            <div class="section-header"><div><h2 class="section-title">Операции Control Plane</h2><p class="setting-help">Инструменты обслуживания сервера. Действия выполняются на текущем Control Plane.</p></div></div>
            <Card>
                <div class="section-header"><div><h3>Состояние Control Plane</h3><p class="setting-help">Проверка соединения с БД, диска и ресурсов процесса.</p></div><Button size="sm" on:click={loadAdminSystemData} disabled={systemHealthLoading}>Проверить</Button></div>
                {#if systemHealthLoading}<p class="setting-help">Проверка…</p>
                {:else if systemHealth}
                    <div class="health-grid">
                        <div><small>Общий статус</small><strong class:failed={systemHealth.status !== 'ok'}>{systemHealth.status}</strong></div>
                        <div><small>База данных</small><strong class:failed={systemHealth.database !== 'ok'}>{systemHealth.database}</strong></div>
                        <div><small>Подключённые Agent</small><strong>{systemHealth.connected_agents}</strong></div>
                        <div><small>Uptime</small><strong>{Math.floor((systemHealth.uptime_seconds || 0) / 3600)} ч {Math.floor(((systemHealth.uptime_seconds || 0) % 3600) / 60)} мин</strong></div>
                        <div><small>Память процесса</small><strong>{(systemHealth.memory_alloc_bytes / 1024 / 1024).toFixed(1)} MiB</strong></div>
                        <div><small>Goroutines</small><strong>{systemHealth.goroutines}</strong></div>
                        {#if systemHealth.disk_available_bytes !== undefined}<div><small>Свободно на диске</small><strong>{(systemHealth.disk_available_bytes / 1024 / 1024 / 1024).toFixed(2)} GiB</strong></div>{/if}
                        {#if systemHealth.disk_total_bytes !== undefined}<div><small>Всего на диске</small><strong>{(systemHealth.disk_total_bytes / 1024 / 1024 / 1024).toFixed(2)} GiB</strong></div>{/if}
                    </div>
                    <p class="setting-help">Последняя проверка: {new Date(systemHealth.checked_at).toLocaleString()}</p>
                {:else}<p class="setting-help">Данные о состоянии пока не загружены.</p>{/if}
            </Card>
            {#if !isReadOnlyAdmin}
            <Card>
                <h3>Резервная копия Control Plane</h3>
                <p class="setting-help">Создаёт сжатый SQL-дамп базы данных Control Plane в каталоге резервных копий. Файлы и конфигурация Termux в этот дамп не входят.</p>
                <div class="setting-actions"><Button on:click={createAdminBackup} disabled={backupBusy}>{backupBusy ? 'Создание резервной копии…' : 'Создать резервную копию'}</Button></div>
                {#if backupResult}
                    <div class="backup-result"><strong>Резервная копия создана</strong>{#if backupResult.file_name}<code>{backupResult.file_name}</code>{/if}{#if backupResult.size_bytes}<span>{(backupResult.size_bytes / 1024 / 1024).toFixed(2)} MiB</span>{/if}</div>
                {/if}
            </Card>
            {/if}
            <Card>
                <h3>Журналы и диагностика</h3>
                <p class="setting-help">Открывай системные журналы при проблемах запуска, интеграций, базы данных или Agent.</p>
                <div class="setting-actions"><a class="admin-action-link" href="/logs/system">Системные журналы ↗</a><a class="admin-action-link" href="/logs">Журналы платформы ↗</a></div>
            </Card>
            <Card>
                <h3>Экспорт данных</h3>
                <p class="setting-help">Выгрузка списка аккаунтов в CSV для анализа и локального хранения. Экспорт доступен только администратору.</p>
                <div class="setting-actions"><a class="admin-action-link" href="/admin/api/users/export.csv">Скачать пользователей CSV</a></div>
            </Card>
        </div>
    {:else if activeTab === 'subscriptions'}
        <div class="platform-settings">
            <div class="section-header">
                <div><h2 class="section-title">Тарифы Yevqo</h2><p class="setting-help">Изменения применяются к новым подключениям Agent и проверкам доступа к REST API. Текущие аккаунты не переключаются автоматически. Каталог тарифов — единый источник настроек для админки, профиля и серверных проверок.</p></div>
                <Button size="sm" variant="default" on:click={loadSubscriptionPlans} disabled={subscriptionsLoading}>Обновить</Button>
            </div>
            <Card>
                <h3>Ресурсы устройств пользователей</h3>
                <p class="setting-help">CPU и RAM личных устройств не ограничиваются тарифом Yevqo. Владелец устройства самостоятельно распоряжается его ресурсами. Yevqo отображает доступные метрики и может предупреждать о высокой нагрузке или нехватке памяти, но не устанавливает принудительные квоты CPU/RAM.</p>
            </Card>
            {#if subscriptionsLoading}
                <div class="empty">Загрузка тарифов…</div>
            {:else if subscriptionPlans.length}
                <div class="stats-grid subscription-plans">
                    {#each subscriptionPlans as plan (plan.code)}
                        <Card>
                            <div class="subscription-plan-head"><h3>{plan.name}</h3><span class="section-count">{plan.code.toUpperCase()}</span></div>
                            <label for="price-{plan.code}">Цена в месяц (€)</label>
                            <input id="price-{plan.code}" type="number" min="0" max="999999.99" step="0.01" bind:value={plan.price_input} disabled={plan.code === 'free'} />
                            {#if plan.code === 'pro' && Number(plan.price_input) === 0}<p class="setting-help">Pro временно бесплатен. Установи цену выше нуля и подключи внешний billing server, когда будешь готов включить оплату.</p>{/if}
                            {#if plan.code === 'free'}<p class="setting-help">Free остаётся бесплатным.</p>{/if}
                            <label class="checkbox-line"><input type="checkbox" bind:checked={plan.api_enabled} /> Доступ к Yevqo REST API и API keys</label>
                        </Card>
                    {/each}
                </div>
                <div class="setting-actions"><Button on:click={saveSubscriptionPlans} disabled={subscriptionsSaving}>{subscriptionsSaving ? 'Сохранение…' : 'Сохранить тарифы'}</Button></div>
            {:else}
                <Card><p class="setting-help">Каталог тарифов пока пуст. Проверь, что миграция 035_subscription_catalog.sql применена при запуске Control Plane.</p></Card>
            {/if}
            <Card>
                <h3>Управление подписками пользователей</h3>
                <p class="setting-help">Выбери пользователя, чтобы открыть его карточку и назначить Free, Pro или Advanced. Основной администратор сохраняет полный доступ; заблокированные аккаунты остаются заблокированными.</p>
                {#if users.length}
                    <div class="users-list subscription-users">
                        {#each filteredUsers as user (user.id)}
                            <button class="user-row subscription-user-row" type="button" on:click={() => openUser(user)}>
                                <span class="user-info"><span class="user-name">{user.username}<span class="user-status {statusClass(user.status)}">{statusLabel(user.status)}</span></span><span class="user-meta">{user.email || ('ID ' + user.id)}</span></span>
                                <span class="subscription-open">Управлять тарифом →</span>
                            </button>
                        {/each}
                    </div>
                    {#if total > 50}
                        <div class="pagination"><Button size="sm" variant="default" on:click={() => changePage(-1)} disabled={page <= 1}>Назад</Button><span class="page-info">Страница {page} из {Math.ceil(total / 50)}</span><Button size="sm" variant="default" on:click={() => changePage(1)} disabled={page >= Math.ceil(total / 50)}>Далее</Button></div>
                    {/if}
                {:else}
                    <p class="setting-help">Пользователи не найдены.</p>
                {/if}
            </Card>
            <Card>
                <h3>Платежи и автоматическое продление</h3>
                <p class="setting-help">Платёжная обработка вынесена на отдельный сервер. Для включения самостоятельной оплаты настрой на сервере Yevqo переменные YEVQO_BILLING_API_URL (HTTPS origin отдельного billing API), YEVQO_BILLING_API_SECRET, YEVQO_BILLING_WEBHOOK_SECRET и YEVQO_PUBLIC_URL (публичный HTTPS origin панели), затем разверни совместимый billing API. До этого тарифы назначаются вручную. Данные банковских карт Yevqo не получает.</p>
            </Card>
        </div>
    {:else}
    <!-- Статистика -->
    {#if stats}
        <div class="stats-grid">
            <Card padding="sm">
                <div class="stat-label">Пользователей</div>
                <div class="stat-value">{stats.total_users || 0}</div>
            </Card>
            <Card padding="sm">
                <div class="stat-label">Коммерческих</div>
                <div class="stat-value">{stats.commercial_users || 0}</div>
            </Card>
            <Card padding="sm">
                <div class="stat-label">Заблокированных</div>
                <div class="stat-value">{stats.blocked_users || 0}</div>
            </Card>
            <Card padding="sm">
                <div class="stat-label">Устройств</div>
                <div class="stat-value">{stats.total_devices || 0}</div>
            </Card>
            <Card padding="sm">
                <div class="stat-label">Сайтов</div>
                <div class="stat-value">{stats.total_sites || 0}</div>
            </Card>
            <Card padding="sm">
                <div class="stat-label">Запущенных</div>
                <div class="stat-value">{stats.running_sites || 0}</div>
            </Card>
            <Card padding="sm">
                <div class="stat-label">Онлайн</div>
                <div class="stat-value">{stats.online_devices || 0}</div>
            </Card>
        </div>
    {/if}

    <!-- Пользователи -->
    <div class="section-header">
        <h2 class="section-title">Пользователи</h2>
        <span class="section-count">показано: {filteredUsers.length} · всего: {total}</span>
    </div>
    <div class="user-toolbar">
        <input aria-label="Поиск пользователей" bind:value={userSearch} placeholder="Поиск по всем аккаунтам: имя, email или ID…" />
        <select aria-label="Фильтр по статусу" bind:value={userStatusFilter}>
            <option value="all">Все аккаунты</option><option value="free">Free</option><option value="pro">Pro</option><option value="advanced">Advanced</option><option value="commercial">Коммерческие</option><option value="blocked">Заблокированные</option>
        </select>
        <Button size="sm" on:click={applyUserFilters}>Применить</Button><Button size="sm" variant="default" on:click={() => { userSearch = ''; userStatusFilter = 'all'; applyUserFilters(); }}>Сбросить</Button>
    </div>

    {#if filteredUsers.length === 0}
        <div class="empty">
            <p>{users.length ? 'По заданным условиям пользователи не найдены' : 'Пользователей пока нет'}</p>
        </div>
    {:else}
        <div class="users-list">
            {#each users as user (user.id)}
                <Card clickable on:click={() => openUser(user)}>
                    <div class="user-row">
                        <div class="user-info">
                            <div class="user-name">
                                {user.username}
                                <span class="user-status {statusClass(user.status)}">
                                    {statusLabel(user.status)}
                                </span>
                            </div>
                            <div class="user-meta">
                                {user.email} · ID: {user.id}
                            </div>
                        </div>
                        <div class="user-stats">
                            <div class="user-stat">
                                <div class="user-stat-label">Создан</div>
                                <div class="user-stat-value">{new Date(user.created_at).toLocaleDateString()}</div>
                            </div>
                        </div>
                    </div>
                </Card>
            {/each}
        </div>

        <!-- Пагинация -->
        {#if total > 50}
            <div class="pagination">
                <Button size="sm" disabled={page === 1} on:click={() => changePage(-1)}>
                    Назад
                </Button>
                <span class="page-info">Страница {page} из {Math.ceil(total / 50)}</span>
                <Button size="sm" disabled={page >= Math.ceil(total / 50)} on:click={() => changePage(1)}>
                    Вперёд
                </Button>
            </div>
        {/if}
    {/if}
{/if}
{/if}

<style>
    .error-mode-control { display:flex; align-items:center; flex-wrap:wrap; gap:10px; margin:12px 0; color:var(--text-muted); font-size:12px; }
    .error-mode-control label { display:inline-flex; align-items:center; gap:7px; color:var(--text-main); cursor:pointer; }
    .error-mode-control input { accent-color:var(--accent); }
    .error-mode-control small { color:var(--text-muted); }
    .admin-error { max-width:860px; margin:16px 0; padding:14px 16px; border:1px solid var(--danger); border-radius:10px; background:color-mix(in srgb, var(--danger) 7%, var(--bg-surface)); color:var(--text-main); }
    .admin-error-heading { display:flex; justify-content:space-between; align-items:center; gap:12px; }
    .admin-error-heading button { border:0; background:transparent; color:var(--text-muted); font-size:20px; cursor:pointer; }
    .admin-error p { white-space:pre-wrap; overflow-wrap:anywhere; margin:10px 0; }
    .admin-error dl { display:grid; gap:6px; margin:10px 0; }
    .admin-error dl div { display:flex; flex-wrap:wrap; gap:8px; }
    .admin-error dt { color:var(--text-muted); min-width:105px; }
    .admin-error dd { margin:0; overflow-wrap:anywhere; }
    .admin-error small { color:var(--text-muted); }
    .user-toolbar { display:flex; gap:10px; flex-wrap:wrap; margin:0 0 14px; }
    .user-toolbar input, .user-toolbar select { min-width:190px; flex:1; padding:10px 12px; border:1px solid var(--border); border-radius:8px; background:var(--bg-surface); color:var(--text-main); }
    .admin-action-link { display:inline-flex; align-items:center; padding:9px 12px; border:1px solid var(--border); border-radius:8px; color:var(--text-main); text-decoration:none; }
    .admin-action-link:hover { border-color:var(--accent); }
    .backup-result { display:flex; flex-wrap:wrap; gap:12px; margin-top:14px; color:var(--text-muted); font-size:12px; }
    .backup-result strong { color:var(--success); }
    .backup-result code { overflow-wrap:anywhere; }
    .admin-audit-list { display:flex; flex-direction:column; gap:0; }
    .admin-audit-row { display:grid; grid-template-columns:minmax(150px,1.3fr) minmax(100px,.7fr) minmax(150px,1fr) minmax(90px,.8fr); gap:12px; align-items:center; padding:12px 0; border-bottom:1px solid var(--border); font-size:12px; }
    .admin-audit-row:last-child { border-bottom:0; }
    .admin-audit-row small { display:block; color:var(--text-muted); margin-top:4px; }
    .admin-audit-row code { overflow-wrap:anywhere; color:var(--text-muted); }
    .admin-audit-row .failed, .health-grid .failed { color:var(--danger); }
    .admin-role-chip { padding:4px 8px; border:1px solid var(--border); border-radius:6px; width:max-content; }
    .admin-access-form { display:grid; grid-template-columns:1fr 1fr auto; gap:10px; align-items:center; }
    .admin-access-form input, .admin-access-form select { min-width:0; padding:10px 12px; border:1px solid var(--border); border-radius:8px; background:var(--bg-surface); color:var(--text-main); }
    .health-grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(140px,1fr)); gap:12px; }
    .health-grid div { display:flex; flex-direction:column; gap:5px; padding:12px; border:1px solid var(--border); border-radius:8px; }
    .health-grid small { color:var(--text-muted); }
    @media (max-width:760px) { .admin-audit-row { grid-template-columns:1fr 1fr; } .admin-access-form { grid-template-columns:1fr; } }
    .admin-tabs { display:flex; gap:8px; margin: 18px 0 24px; border-bottom:1px solid var(--border); }
    .admin-tabs button { background:transparent; color:var(--text-muted); border:0; border-bottom:2px solid transparent; padding:10px 12px; cursor:pointer; }
    .admin-tabs button.active { color:var(--text-main); border-color:var(--accent, #8AB4FF); }
    .admin-operations { max-width:860px; }
    .admin-operations .setting-actions { display:flex; gap:8px; flex-wrap:wrap; }
    .platform-settings { display:flex; flex-direction:column; gap:12px; max-width:860px; }
    .platform-settings h3 { margin:0 0 8px; font-size:14px; }
    .platform-settings label { display:block; margin:12px 0 6px; color:var(--text-muted); font-size:12px; }
     .platform-settings input:not([type=checkbox]), .platform-settings textarea, .platform-settings select { width:100%; box-sizing:border-box; padding:10px 12px; border:1px solid var(--border); border-radius:8px; background:var(--bg-surface); color:var(--text-main); }
    .setting-help { color:var(--text-muted); font-size:12px; line-height:1.6; margin:4px 0 12px; }
    .callback-row { display:flex; gap:8px; align-items:center; flex-wrap:wrap; }
    .callback-row code { flex:1; padding:10px; background:var(--bg-elevated); border-radius:7px; overflow-wrap:anywhere; }
    .callback-row button { padding:8px 10px; border:1px solid var(--border); background:transparent; color:var(--text-main); border-radius:7px; }
    .secret-state { font-size:12px; color:var(--text-muted); margin-top:10px; }
    .configured { color:var(--success); }
    .checkbox-line { display:flex!important; align-items:center; gap:8px; }
    .setting-actions { display:flex; justify-content:flex-end; margin-top:16px; }
    .export-link {
        display: inline-flex;
        align-items: center;
        margin-top: 10px;
        padding: 8px 12px;
        border: 1px solid var(--border);
        border-radius: 8px;
        color: var(--text-main);
        text-decoration: none;
        font-size: 12px;
    }
    .export-link:hover { background: var(--bg-elevated); color: #fff; }

    .stats-grid {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
        gap: 8px;
        margin-bottom: 32px;
    }

    .stat-label {
        font-size: 11px;
        color: var(--text-muted);
        text-transform: uppercase;
        letter-spacing: 0.04em;
    }

    .stat-value {
        font-size: 20px;
        font-weight: 600;
        color: var(--text-main);
        margin-top: 4px;
        font-family: ui-monospace, monospace;
    }

    .subscription-plans { margin-bottom: 16px; }
    .subscription-plan-head { display:flex; align-items:baseline; justify-content:space-between; gap:12px; }
    .subscription-plan-head h3 { margin:0; font-size:15px; color:var(--text-main); }
    .subscription-plan-head strong { font-size:20px; color:var(--text-main); white-space:nowrap; }
    .subscription-plan-head small { font-size:11px; font-weight:400; color:var(--text-muted); }
    .subscription-plans ul { padding-left:18px; color:var(--text-muted); font-size:12px; line-height:1.8; }
    .subscription-state { display:inline-block; margin-top:8px; color:var(--text-muted); font-size:11px; }
    .subscription-users { margin-top:12px; }
    .subscription-user-row { width:100%; border:1px solid var(--border); background:var(--bg-surface); border-radius:8px; padding:12px; text-align:left; cursor:pointer; }
    .subscription-user-row:hover { border-color:var(--accent); }
    .subscription-open { color:var(--accent); font-size:12px; white-space:nowrap; }
    .section-header {
        display: flex;
        justify-content: space-between;
        align-items: center;
        margin-bottom: 16px;
    }

    .section-title {
        font-size: 14px;
        font-weight: 600;
        color: var(--text-main);
    }

    .section-count {
        font-size: 12px;
        color: var(--text-muted);
    }

    .users-list {
        display: flex;
        flex-direction: column;
        gap: 8px;
    }

    .user-row {
        display: flex;
        justify-content: space-between;
        align-items: center;
        gap: 16px;
    }

    .user-info {
        min-width: 0;
        flex: 1;
    }

    .user-name {
        font-size: 14px;
        font-weight: 500;
        color: var(--text-main);
        display: flex;
        align-items: center;
        gap: 8px;
        flex-wrap: wrap;
    }

    .user-status {
        font-size: 10px;
        padding: 2px 6px;
        border-radius: 4px;
        font-weight: 500;
        text-transform: uppercase;
        letter-spacing: 0.04em;
    }

    .status-free {
        background: var(--bg-elevated);
        color: var(--text-muted);
    }

    .status-commercial {
        background: rgba(34, 197, 94, 0.1);
        color: var(--success);
    }

    .status-pro {
        background: color-mix(in srgb, var(--accent) 12%, transparent);
        color: var(--accent);
    }

    .status-blocked {
        background: rgba(239, 68, 68, 0.1);
        color: var(--danger);
    }

    .user-meta {
        font-family: ui-monospace, monospace;
        font-size: 11px;
        color: var(--text-muted);
        margin-top: 4px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }

    .user-stats {
        display: flex;
        gap: 24px;
        flex-shrink: 0;
    }

    .user-stat {
        text-align: right;
    }

    .user-stat-label {
        font-size: 11px;
        color: var(--text-muted);
    }

    .user-stat-value {
        font-size: 13px;
        color: var(--text-muted);
        font-family: ui-monospace, monospace;
        margin-top: 2px;
    }

    .pagination {
        display: flex;
        align-items: center;
        justify-content: center;
        gap: 16px;
        margin-top: 24px;
    }

    .page-info {
        font-size: 12px;
        color: var(--text-muted);
    }
</style>
