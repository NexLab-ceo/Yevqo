<script>
 import {formatDate} from '$lib/date.js';
    import { onMount } from 'svelte';
    import { locale } from '$lib/i18n.js';
    import { page } from '$app/stores';
    import { goto } from '$app/navigation';
    import { getDevice, deleteDevice, renameDevice, sendCommand, listLogs, refreshDeviceMetrics } from '$lib/api.js';
    import { notify } from '$lib/stores.js';
    import Button from '$lib/components/Button.svelte';
    import StatusDot from '$lib/components/StatusDot.svelte';
    import Modal from '$lib/components/Modal.svelte';

    let device = null;
    let displayNameInput = '';
    let renameBusy = false;
    let activeTab='overview',deviceLogs=[],logsLoading=false;
    $: ru=$locale!=='en';
    let online = false;
    let loading = true;
    let showDeleteModal = false;
    let busy = false;
    let metrics=null, diagnostics=null, diagnosticsBusy=false, portInput='8080', portResult=null, portBusy=false, controlPlaneLatencyMs=null;
    function decodePayload(payload){try{return typeof payload==='string'?JSON.parse(atob(payload)):payload||{}}catch{return {}}}
    function formatDuration(seconds){if(!seconds)return '—';const days=Math.floor(seconds/86400),hours=Math.floor(seconds%86400/3600),minutes=Math.floor(seconds%3600/60);return [days?days+' д.':'',hours?hours+' ч.':'',minutes+' мин.'].filter(Boolean).join(' ')||'< 1 мин.';}
    async function loadDiagnostics(){if(!online)return;diagnosticsBusy=true;const started=performance.now();const r=await sendCommand(device.id,'get_device_diagnostics',{});if(r.ok&&r.data?.ok){controlPlaneLatencyMs=Math.round(performance.now()-started);diagnostics=decodePayload(r.data.payload)}else notify(r.error||r.data?.message||'Не удалось получить диагностику','error');diagnosticsBusy=false;}
    async function refreshMetrics(){const r=await refreshDeviceMetrics(device.id);if(r.ok)metrics=r.data.metrics||null;else notify(r.error||'Не удалось обновить метрики','error');}
    async function checkPort(){const port=Number(portInput);if(!Number.isInteger(port)||port<1||port>65535){notify('Укажи порт от 1 до 65535','error');return}portBusy=true;const r=await sendCommand(device.id,'check_device_port',{port});if(r.ok&&r.data?.ok)portResult=decodePayload(r.data.payload);else notify(r.error||r.data?.message||'Проверка порта не удалась','error');portBusy=false;}
    async function runAgentAction(action){if(!confirm(action==='update_agent'?'Запустить проверку и установку обновления Agent?':'Перезапустить Agent на устройстве?'))return;busy=true;const r=await sendCommand(device.id,action,{});busy=false;if(r.ok&&r.data?.ok){notify(r.data.message||'Команда отправлена','success')}else notify(r.error||r.data?.message||'Команда не выполнена','error');}

    // Загружаем данные устройства.
    onMount(async () => {
        await loadDevice();
        loading = false;
    });

    async function loadDevice() {
        const id = $page.params.id;
        const res = await getDevice(id);
        if (!res.ok) {
            notify(res.error || 'Устройство не найдено', 'error');
            goto('/');
            return;
        }
        device = res.data.device;
        displayNameInput = device.display_name || device.hostname || '';
        online = res.data.online;
        if(online){await Promise.all([refreshMetrics(),loadDiagnostics()]);}
    }

    async function selectTab(tab){activeTab=tab;if(tab==='activity'&&!deviceLogs.length){logsLoading=true;const r=await listLogs(100);if(r.ok)deviceLogs=(r.data.logs||[]).filter(x=>x.device===device?.hostname);else notify(r.error||'Could not load device activity','error');logsLoading=false}}

    async function saveDeviceName() {
        const name = displayNameInput.trim();
        if (!name || name.length > 80) { notify(ru ? 'Название должно содержать от 1 до 80 символов' : 'Name must contain 1–80 characters', 'error'); return; }
        renameBusy = true;
        const res = await renameDevice(device.id, name);
        renameBusy = false;
        if (!res.ok) { notify(res.error || 'Не удалось переименовать устройство', 'error'); return; }
        device = res.data.device;
        displayNameInput = device.display_name || name;
        notify(ru ? 'Название устройства сохранено' : 'Device name saved', 'success');
    }

    // Отвязка устройства.
    async function confirmDelete() {
        const res = await deleteDevice(device.id);
        if (res.ok) {
            notify('Устройство отвязано', 'success');
            goto('/');
        } else {
            notify(res.error || 'Ошибка', 'error');
        }
    }

</script>

{#if loading}
    <div class="empty">Загрузка...</div>
{:else if device}
    <!-- Header -->
    <div class="page-header">
        <div>
            <h1 class="page-title">{device.display_name || device.hostname || 'Устройство'}</h1>
            <p class="page-desc">
                {device.device_id.slice(0, 8)} · {device.tailscale_ip || 'без IP'}
            </p>
        </div>
        <div class="header-actions">
            <span class="status">
                <StatusDot status={online ? 'online' : 'offline'} />
                {online ? 'Онлайн' : 'Офлайн'}
            </span>
            <Button variant="danger" size="sm" on:click={() => showDeleteModal = true}>
                Отвязать
            </Button>
        </div>
    </div>

    <nav class="device-tabs"><button class:active={activeTab==='overview'} on:click={()=>selectTab('overview')}>{ru?'Обзор':'Overview'}</button><button class:active={activeTab==='projects'} on:click={()=>selectTab('projects')}>{ru?'Проекты':'Projects'}</button><button class:active={activeTab==='activity'} on:click={()=>selectTab('activity')}>{ru?'Активность':'Activity'}</button><button class:active={activeTab==='settings'} on:click={()=>selectTab('settings')}>{ru?'Настройки':'Settings'}</button></nav>
    {#if activeTab==='overview'}
    <div class="device-capabilities">
        <span class="device-platform">{device.platform || 'Платформа не определена'} · {device.architecture || 'архитектура неизвестна'}</span>
        {#each (device.capabilities || []) as capability (capability)}
            <span class="capability-chip">{capability}</span>
        {/each}
    </div>

    <section class="device-info-grid">
      <article class="info-card"><div class="info-label">ЛОКАЛЬНЫЙ IP</div><strong class="info-value mono">{diagnostics?.local_ip||'—'}</strong><small>Адрес Android-устройства</small></article>
      <article class="info-card"><div class="info-label">AGENT VERSION</div><strong class="info-value">{device.agent_version||'—'}</strong><small>Последний heartbeat: {device.last_seen?formatDate(device.last_seen):'—'}</small></article>
      <article class="info-card"><div class="info-label">UPTIME ТЕЛЕФОНА</div><strong class="info-value">{formatDuration(diagnostics?.device_uptime_seconds)}</strong><small>Работа агента: {formatDuration(diagnostics?.agent_uptime_seconds)}</small></article>
    </section>
    <section class="device-section">
      <div class="section-header"><div><h2 class="section-title">Ресурсы устройства</h2><p class="page-desc">Данные, полученные непосредственно от Agent</p></div><Button size="sm" disabled={!online||diagnosticsBusy} on:click={()=>{refreshMetrics();loadDiagnostics()}}>Обновить</Button></div>
      <div class="resource-grid">
       <div class="resource-tile"><span>CPU</span><strong>{metrics?.cpu_percent!=null?metrics.cpu_percent.toFixed(1)+'%':'—'}</strong><div class="meter"><i style:width={(metrics?.cpu_percent||0)+'%'}></i></div></div>
       <div class="resource-tile"><span>RAM</span><strong>{metrics?.memory_total_bytes?((metrics.memory_total_bytes-metrics.memory_available_bytes)/1073741824).toFixed(2)+' / '+(metrics.memory_total_bytes/1073741824).toFixed(2)+' GB':'—'}</strong><div class="meter"><i style:width={(metrics?.memory_total_bytes?100*(metrics.memory_total_bytes-metrics.memory_available_bytes)/metrics.memory_total_bytes:0)+'%'}></i></div></div>
       <div class="resource-tile"><span>ДИСК</span><strong>{metrics?.storage_total_bytes?((metrics.storage_total_bytes-metrics.storage_available_bytes)/1073741824).toFixed(2)+' / '+(metrics.storage_total_bytes/1073741824).toFixed(2)+' GB':'—'}</strong><div class="meter"><i style:width={(metrics?.storage_total_bytes?100*(metrics.storage_total_bytes-metrics.storage_available_bytes)/metrics.storage_total_bytes:0)+'%'}></i></div></div>
       <div class="resource-tile"><span>ТЕМПЕРАТУРА</span><strong>{metrics?.temperature_celsius!=null?metrics.temperature_celsius.toFixed(1)+' °C':'Нет датчика'}</strong><small>Зависит от доступности sysfs</small></div>
      </div>
    </section>
    <section class="device-info-grid">
      <article class="info-card battery-card"><div class="info-label">БАТАРЕЯ</div><strong class="info-value">{diagnostics?.battery_percent!=null?diagnostics.battery_percent+'%':'Недоступно'}</strong><small>{diagnostics?.battery_status||'Состояние не определено'}</small></article>
      <article class="info-card"><div class="info-label">ДИАГНОСТИКА</div><strong class="info-value">{online?(controlPlaneLatencyMs!=null?'Ответ за '+controlPlaneLatencyMs+' мс':'Agent отвечает'):'Устройство офлайн'}</strong><small>Проверка связи с Control Plane выполняется через WebSocket-команду</small><Button size="sm" disabled={!online||diagnosticsBusy} on:click={loadDiagnostics}>{diagnosticsBusy?'Проверяем…':'Проверить связь'}</Button></article>
    </section>
    <section class="device-section">
      <div class="section-header"><div><h2 class="section-title">Установленные пакеты</h2><p class="page-desc">Версии, найденные в PATH Android / Termux</p></div></div>
      <div class="package-grid">{#each ['php','node','git','cloudflared'] as pkg}<div class="package-row"><span>{pkg}</span><strong>{diagnostics?.packages?.[pkg]?.installed?(diagnostics.packages[pkg].version||'Установлен'):'Не установлен'}</strong></div>{/each}</div>
    </section>
    <section class="device-section">
      <div class="section-header"><div><h2 class="section-title">Управление Agent</h2><p class="page-desc">Обновление и перезапуск службы на телефоне</p></div></div>
      <div class="agent-actions"><Button size="sm" variant="primary" disabled={!online||busy} on:click={()=>runAgentAction('update_agent')}>Обновить Agent</Button><Button size="sm" disabled={!online||busy} on:click={()=>runAgentAction('restart_agent')}>Перезапустить Agent</Button></div>
    </section>
    <section class="device-section">
      <div class="section-header"><div><h2 class="section-title">Логи Agent</h2><p class="page-desc">Последние записи службы runit</p></div><Button size="sm" disabled={!online||diagnosticsBusy} on:click={loadDiagnostics}>Обновить логи</Button></div>
      <pre class="agent-log">{diagnostics?.agent_logs||'Логи пока недоступны. Проверь наличие svlogtail в Termux.'}</pre>
    </section>
    <section class="device-section">
      <div class="section-header"><div><h2 class="section-title">Порты</h2><p class="page-desc">Список TCP-портов в состоянии LISTEN</p></div></div>
      <div class="ports-list">{#if diagnostics?.listening_ports?.length}{#each diagnostics.listening_ports as port}<span class="port-chip">{port}</span>{/each}{:else}<span class="muted">Нет доступных данных о слушающих портах</span>{/if}</div>
      <div class="port-check"><input class="input" type="number" min="1" max="65535" bind:value={portInput} placeholder="Например, 8080"/><Button size="sm" disabled={!online||portBusy} on:click={checkPort}>{portBusy?'Проверяем…':'Проверить порт'}</Button>{#if portResult}<span class:port-open={portResult.listening} class:port-closed={!portResult.listening}>:{portResult.port} — {portResult.listening?'слушается':'свободен'}</span>{/if}</div>
    </section>

    {:else if activeTab==='projects'}
      <section class="panel device-tab-panel"><h2>{ru?'Проекты устройства':'Device projects'}</h2>{#if $page.url.searchParams.get('project_id')}<p>{ru?'Открыта карточка устройства из проекта.':'This device was opened from a project.'}</p><a class="device-tab-link" href={'/projects/'+$page.url.searchParams.get('project_id')}>{ru?'Открыть проект':'Open project'} →</a>{:else}<p>{ru?'Связи устройств с проектами управляются из карточки проекта.':'Device-to-project membership is managed from the project details page.'}</p><a class="device-tab-link" href="/projects">{ru?'Открыть проекты':'Open projects'} →</a>{/if}</section>
    {:else if activeTab==='activity'}
      <section class="panel device-tab-panel"><h2>{ru?'Активность устройства':'Device activity'}</h2>{#if logsLoading}<div class="empty">{ru?'Загрузка…':'Loading…'}</div>{:else if deviceLogs.length}{#each deviceLogs as event}<div class="device-log-row"><strong>{String(event.action||'event').replaceAll('_',' ')}</strong><small>{event.created_at?formatDate(event.created_at):'—'}</small><p>{typeof event.details==='string'?event.details:JSON.stringify(event.details||{})}</p></div>{/each}{:else}<div class="empty">{ru?'Событий для этого устройства пока нет.':'No activity recorded for this device yet.'}</div>{/if}</section>
    {:else}
      <section class="panel device-tab-panel"><h2>{ru?'Настройки устройства':'Device settings'}</h2><div class="device-name-editor"><label for="device-display-name">{ru?'Название устройства':'Device name'}</label><div><input id="device-display-name" class="input" bind:value={displayNameInput} maxlength="80" placeholder={device.hostname||'Android device'} /><Button size="sm" disabled={renameBusy||!displayNameInput.trim()} on:click={saveDeviceName}>{renameBusy?(ru?'Сохранение…':'Saving…'):(ru?'Сохранить название':'Save name')}</Button></div></div><div class="device-setting"><span>Device ID</span><strong>{device.device_id}</strong></div><div class="device-setting"><span>{ru?'Операционная система':'Operating system'}</span><strong>{device.platform||'—'} · {device.architecture||'—'}</strong></div><div class="device-setting"><span>Agent</span><strong>{device.agent_version||'—'}</strong></div><div class="device-setting"><span>IP</span><strong>{device.tailscale_ip||'—'}</strong></div><p class="settings-note">{ru?'Название хранится в Yevqo и не сбрасывается при переподключении устройства.':'The custom name is stored in Yevqo and remains after reconnecting the Agent.'}</p><Button variant="danger" on:click={()=>showDeleteModal=true}>{ru?'Отвязать устройство':'Unpair device'}</Button></section>
    {/if}
    <!-- Модалка: удаление -->
    <Modal open={showDeleteModal} title="Отвязать устройство?" onClose={() => showDeleteModal = false}>
        <p class="modal-text">
            Устройство будет отвязано от аккаунта. Сайты на нём останутся, но управлять ими через панель будет нельзя.
        </p>
        <svelte:fragment slot="footer">
            <Button on:click={() => showDeleteModal = false}>Отмена</Button>
            <Button variant="danger" on:click={confirmDelete}>Отвязать</Button>
        </svelte:fragment>
    </Modal>

{/if}

<style>
.agent-actions{display:flex;gap:8px;flex-wrap:wrap;margin-top:12px}.agent-log{margin-top:12px;padding:12px;max-height:300px;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;background:var(--bg-base);border:1px solid var(--border);border-radius:8px;color:var(--text-muted);font:9px/1.6 var(--mono)}
.device-info-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:10px;margin:14px 0}.info-card,.device-section{min-width:0;background:var(--bg-card);border:1px solid var(--border);border-radius:11px;padding:14px}.info-label,.resource-tile>span{font-size:8px;letter-spacing:.1em;font-weight:750;color:var(--text-muted)}.info-value{display:block;margin:9px 0 4px;font-size:18px;letter-spacing:-.03em;color:var(--text-main)}.info-card small{display:block;font-size:9px;color:var(--text-muted);margin-bottom:8px}.mono{font-family:var(--mono)}.device-section{margin:12px 0}.resource-grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:9px;margin-top:13px}.resource-tile{padding:12px;border:1px solid var(--border);border-radius:8px;background:var(--bg-base);min-width:0}.resource-tile strong{display:block;margin:8px 0;font-size:14px;overflow-wrap:anywhere}.resource-tile small{font-size:8px;color:var(--text-muted)}.meter{height:4px;background:var(--bg-elevated);border-radius:5px;overflow:hidden}.meter i{display:block;height:100%;background:var(--accent);border-radius:5px;max-width:100%}.package-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px;margin-top:12px}.package-row{display:flex;justify-content:space-between;align-items:center;gap:8px;padding:10px;border:1px solid var(--border);border-radius:8px;font-size:10px}.package-row strong{font-size:9px;color:var(--text-muted);font-weight:500;text-align:right;overflow-wrap:anywhere}.ports-list{display:flex;flex-wrap:wrap;gap:6px;margin:12px 0}.port-chip{padding:5px 8px;border:1px solid var(--border);border-radius:6px;color:var(--accent);font:9px var(--mono)}.port-check{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.port-check input{max-width:170px}.port-open{font-size:9px;color:var(--accent)}.port-closed,.muted{font-size:9px;color:var(--text-muted)}.section-header{display:flex;align-items:center;justify-content:space-between;gap:10px}.section-header .page-desc{margin-top:4px}
@media(max-width:760px){.device-info-grid{grid-template-columns:1fr 1fr}.resource-grid{grid-template-columns:1fr 1fr}}@media(max-width:480px){.device-info-grid,.resource-grid,.package-grid{grid-template-columns:1fr}}
.device-tabs{display:flex;gap:4px;overflow-x:auto;padding:4px;margin-bottom:14px;border:1px solid var(--border);border-radius:8px;background:var(--bg-card)}.device-tabs button{padding:7px 10px;white-space:nowrap;border:0;border-radius:6px;background:transparent;color:var(--text-muted);font-size:10px}.device-tabs button.active{background:var(--bg-elevated);color:var(--accent)}.device-tab-panel{padding:16px}.device-tab-panel h2{font-size:13px;margin-bottom:10px}.device-tab-panel p,.settings-note{font-size:10px;color:var(--text-muted);line-height:1.6}.device-tab-link{display:inline-block;margin-top:10px;color:var(--accent);font-size:10px}.device-log-row,.device-setting{padding:10px 0;border-bottom:1px solid var(--border)}.device-log-row{display:grid;gap:4px}.device-log-row strong,.device-setting strong{font-size:10px}.device-log-row small,.device-setting span{font-size:9px;color:var(--text-muted)}.device-log-row p{overflow-wrap:anywhere}.device-name-editor{display:grid;gap:8px;margin:10px 0 16px}.device-name-editor label{font-size:10px;color:var(--text-muted)}.device-name-editor>div{display:flex;gap:8px}.device-name-editor input{flex:1;min-width:0}.device-setting{display:flex;justify-content:space-between;gap:12px}.settings-note{margin:12px 0}
    .header-actions {
        display: flex;
        align-items: center;
        gap: 12px;
    }

    .status {
        display: inline-flex;
        align-items: center;
        gap: 6px;
        font-size: 12px;
        color: var(--text-muted);
    }

    .device-capabilities{display:flex;align-items:center;gap:7px;flex-wrap:wrap;margin:-8px 0 22px}.device-platform,.capability-chip{font-size:10px;color:var(--text-muted);background:var(--bg-card);border:1px solid var(--border);border-radius:7px;padding:5px 8px}.capability-chip{color:var(--accent)}
    .section-header {
        display: flex;
        justify-content: space-between;
        align-items: center;
        margin: 32px 0 16px;
    }

    .section-title {
        font-size: 14px;
        font-weight: 600;
        color: var(--text-main);
    }

    .modal-text {
        font-size: 13px;
        color: var(--text-muted);
        line-height: 1.6;
    }

    .logs {
        background: var(--bg-base);
        border: 1px solid var(--border);
        border-radius: 6px;
        padding: 12px;
        font-family: ui-monospace, monospace;
        font-size: 11px;
        color: var(--text-muted);
        max-height: 400px;
        overflow: auto;
        white-space: pre-wrap;
        word-break: break-all;
    }
</style>
