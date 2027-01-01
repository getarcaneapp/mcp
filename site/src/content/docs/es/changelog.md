---
title: Registro de cambios
description: Qué trae cada versión de arcane-mcp, para quien lo ejecuta, empezando por la v3.0.0, la primera, y cómo se registran las siguientes.
---

Esta página es para quien instala y ejecuta arcane-mcp. Describe cada versión por lo que te permite hacer y por lo que quizá tengas que cambiar, no commit a commit. Las notas detalladas, commit a commit, están en cada [versión de GitHub](https://github.com/getarcaneapp/mcp/releases).

## Sin publicar

### Cambios de comportamiento

- **`gitops.update` ahora puede pedir confirmación.** La pide cuando `discoverPrune` es `true`, igual que `gitops.create`: a partir de entonces cada ejecución de esa sincronización, también las programadas, puede borrar proyectos y sus ficheros. También la pide cuando se activa `autoSync` en una sincronización que tiene `discoverPrune` activo, porque eso inicia una ejecución así en el momento. Cualquier otro `gitops.update` sigue sin preguntar. Consulta [Seguridad](/mcp/es/safety/#cuando-depende-de-los-argumentos).
- **`git_repository.update` pide ahora confirmación cuando envía `url`.** Las sincronizaciones GitOps del repositorio leen la nueva dirección desde su siguiente ejecución, y una de descubrimiento con `discoverPrune` activo borra entonces los proyectos cuyo fichero compose no está allí.

### Nueva dirección

- **El proyecto está ahora en [getarcaneapp/mcp](https://github.com/getarcaneapp/mcp)**, en la organización de Arcane en GitHub. Estaba en `jmrplens/arcane-mcp`, y los enlaces a esa dirección siguen funcionando. Los nombres de los paquetes de npm, PyPI, NuGet y Homebrew no cambian.
- **La documentación está ahora en [getarcaneapp.github.io/mcp](https://getarcaneapp.github.io/mcp/)**. Estaba en `docs.jmrp.io`.
- **Verificar una versión hasta la v3.2.0** requiere otra forma de `gh attestation verify`, porque su firma nombra la dirección anterior. Consulta [Verificar una versión](/mcp/es/operations/security/#verificar-una-versión).

### Licencia

- **arcane-mcp pasa a la licencia BSD de 3 cláusulas** (`BSD-3-Clause`), la misma que usa Arcane, a partir de la próxima versión. Las versiones hasta la v3.2.0 siguen con la licencia MIT. Si redistribuyes el servidor, incluye con él el nuevo `LICENSE`.

### Versión de Arcane

- Hecha para **Arcane v3.6.0** (antes, v3.5.1). Un Arcane 3.x anterior sigue funcionando: las acciones nuevas se rechazan allí indicando la versión que las añadió, y la ayuda indica las principales diferencias de una versión anterior.
- **559 acciones en 55 dominios**: 8 nuevas, y ninguna eliminada ni renombrada.

### Acciones nuevas

- **Una aplicación de autenticación como segundo factor**: `passkey.totp_registration_begin` devuelve el secreto que se añade a la aplicación y su código QR como imagen, `passkey.totp_registration_finish` la guarda con un código que esta muestra y activa el MFA, `passkey.totp_use` completa un inicio de sesión con un código, `passkey.step_up_totp` vuelve a autenticarte con uno y `passkey.totp_delete` quita la aplicación y pide confirmación. Como las demás acciones sobre tu propia cuenta, necesitan un inicio de sesión (`ARCANE_USERNAME` y `ARCANE_PASSWORD`), salvo `passkey.totp_use`, que es pública. No actives el MFA en la cuenta con la que este servidor inicia sesión: su siguiente inicio de sesión fallaría.
- **`image.untag`** quita una etiqueta de una imagen y nunca la imagen. Pide confirmación. Arcane rechaza la última etiqueta con un 409: para esa se usa `image.delete`.
- **`environment.install_script_get`** devuelve el script que instala un agente de Arcane como servicio de systemd, con Docker Compose o con `docker run`. Solo devuelve el texto, así que puedes leer qué ejecuta el comando de instalación.
- **`s3_destination.authorize`** inicia sesión en Google Drive en dos llamadas. Su última respuesta es una credencial duradera para los ficheros que Arcane guarda allí. El asistente tiene la instrucción de avisarte antes de que inicies sesión, y puedes conectar Google Drive en la propia web de Arcane. El asistente pasa la credencial a `s3_destination.create` o a `s3_destination.update` y no debería repetirla. Para quitar la acción, usa `ARCANE_MCP_EXCLUDE_TOOLS=s3_destination.authorize`. Ninguna prueba en vivo cubre un inicio de sesión que termina bien, porque necesita una cuenta de Google.

### Lo que cambia en Arcane v3.6.0

- **Las copias de seguridad pueden ir a un servidor SFTP o a Google Drive**, no solo a S3. Las acciones de `s3_destination` conservan su nombre y admiten `type` (`s3`, `sftp` o `google_drive`, y `s3` si no se indica). Con SFTP, `s3_destination.test_configuration` devuelve la clave de host que mostró el servidor, y con `hostKey` Arcane rechaza un servidor que muestre otra. Estas copias necesitan que Arcane se ejecute como contenedor del Docker que gestiona, o directamente en ese equipo. Si no, la prueba de conexión pasa y todas las copias fallan con `failed to find Arcane's network for Rustic`. `environment.sync` envía también estos destinos a los agentes, pero no a uno anterior a v3.6.0, y solo lo dice el log del gestor.
- **Una sincronización GitOps puede encontrar tus stacks por sí sola.** `gitops.create` con `mode` `discover` busca ficheros compose en una rama y mantiene una sincronización y un proyecto por cada directorio que tiene uno. `discoverPath`, `discoverInclude` y `discoverExclude` eligen lo que encuentra, y `gitops.list` con `parentSyncId` lista lo que creó.
- **`discoverPrune` borra proyectos.** Está desactivado por defecto. Cuando está activo y el fichero compose de un stack ya no está en su directorio, la siguiente ejecución borra el proyecto con sus contenedores y sus ficheros. Los volúmenes con nombre se quedan. Mover el directorio o cambiarle el nombre cuenta como eso. Cambiar solo el nombre del fichero compose, por otro que Arcane busque, no.
- **Una sincronización de Git sigue aunque se corte su llamada.** Lee `gitops.status` antes de volver a llamar a `gitops.sync`.
- **`${ARCANE_GIT_COMMIT}`**, en los ficheros compose de un proyecto de una sincronización de Git, es el hash completo del commit del que se desplegó. En un stack de Swarm está vacía.
- **Proyectos**: un proyecto con un trabajo terminado cuenta como en marcha cuando otros servicios esperan a ese trabajo, como una migración. Un Arcane anterior lo da como en marcha a medias (`partially running`). `project.compose` muestra la política de descarga de cada trabajo de Compose.
- **Proveedores de variables**: un proveedor puede tener su propia programación, `refreshInterval` de `variable.provider_create` y `variable.provider_update`. `job.list` la muestra como `provider-refresh:<providerId>`, y el trabajo compartido `provider-refresh` se salta entonces ese proveedor. Se ejecuta aunque la programación compartida esté desactivada. Bitwarden Secrets Manager es un preset nuevo de `variable.provider_presets`.
- **Inicios de sesión y usuarios**: `auth.login` dice cómo terminar un inicio de sesión con MFA, con `passkey`, `totp` o ambos en `mfa.methods`. `user.get`, `user.list` y `auth.me` muestran los roles que da cada grupo. Un inicio de sesión OIDC carga la imagen del usuario desde el proveedor, por encima de una puesta a mano con `auth.avatar_upload`.
- **Un aviso cuando la puntuación de riesgo de vulnerabilidades sube demasiado**: pon `vulnerabilityRiskAlertThreshold` con `settings.environment_update` (0, el valor por defecto, lo desactiva). `notification.dispatch`, `notification.test` y los eventos de un dispositivo móvil aceptan `risk_alert`. Un dispositivo registrado antes de actualizar solo lo recibe cuando `mobile_push.device_update` lo activa.
- **Qué usa una imagen**: `vulnerability.overview` nombra sus stacks, proyectos y contenedores, y `usedBy` en `image.list`, los stacks de Swarm. `swarm_stack.list` indica qué stacks tienen una actualización de imagen (`updateInfo`).
- **Agentes**: `environment.deployment_snippets` y `swarm_node.agent_deployment_create` devuelven también `installCommand`, un solo comando que instala el agente. Contiene el token de inscripción, así que no lo compartas, igual que `dockerRun`.
- **Registros**: `registry.create` sin `url` guarda un inicio de sesión de Docker Hub, donde un Arcane anterior responde 400. Un `url` vacío en `registry.update` pasa el registro a Docker Hub.
- **Actualizaciones**: `system.upgrade_check`, `system.upgrade` y `system.upgrade_job_start` sirven también para un Arcane que se ejecuta como binario, fuera de un contenedor.
- **Ajustes**: `instanceName` es el nombre que muestran los títulos del navegador, `oidcPictureClaim`, el claim del que un inicio de sesión OIDC toma la imagen, y `rowActionsStyle`, una preferencia nueva de `auth.profile_update`. `settings.categories` tiene una categoría nueva, `providers`, y `s3destinations` pasa a llamarse `remotedestinations`.
- **Logs, estadísticas y comandos en un contenedor del entorno propio del gestor**: una cuenta que no es administradora global y puede usarlos en todo el entorno recibe ahora un simple 404 si el contenedor no existe. Antes, el flujo se abría y después fallaba.
- **Fechas de un usuario**: `createdAt`, `updatedAt` y `lastLogin` son ahora horas UTC reales. Un Arcane anterior que se ejecuta en otra zona horaria da su hora local marcada como UTC.

### Correcciones

- La guía de copias de seguridad de volúmenes (`arcane://guides/back-up-and-restore-a-volume`) mostraba una programación de seis campos, que Arcane rechaza. Ahora muestra una de cinco.

## v3.2.0 (2026-12-30)

### Cambios de comportamiento

- **Excluir `container.exec` retira también la nueva `container.exec_command`**, porque las dos ejecutan una orden en un contenedor. Si usas `ARCANE_MCP_EXCLUDE_TOOLS=container.exec`, no tienes que cambiar nada. Excluir solo `container.exec_command` deja `container.exec`. Consulta [Seguridad](/mcp/es/safety/#exclusiones).
- **Un registro con inicio de sesión por HTTP sin cifrar** necesita `insecure` a true en Arcane v3.5.1. Ponlo con `registry.update` si consultas uno. Sin él, Arcane no envía las credenciales guardadas y responde 400. Un registro en `localhost` o en una dirección de loopback no lo necesita.
- **`project.destroy` con `removeVolumes`** en Arcane v3.5.1 borra solo los volúmenes que el fichero compose declara ahora. Un volumen que se quitó del fichero desde el último despliegue se queda. Bórralo con `volume.delete`. Si el fichero compose no se puede cargar, o ya no está, borra todos los volúmenes del proyecto que montan sus contenedores, declarados o no.

### Versión de Arcane

- Hecha para **Arcane v3.5.1** (antes, v3.5.0). Un Arcane 3.x anterior sigue funcionando: las acciones nuevas se rechazan allí indicando la versión que las añadió, y la ayuda indica las principales diferencias de una versión anterior.
- **551 acciones en 55 dominios**: 2 nuevas, y ninguna eliminada ni renombrada.

### Acciones nuevas

- **`container.exec_command`** ejecuta un programa en un contenedor sin usar una shell. Funciona en una imagen que no tiene ninguna, admite entrada estándar (hasta 1 MiB) y devuelve por separado la salida estándar, la salida de error y el código de salida. El agente también necesita Arcane v3.5.1. `container.exec` sigue ejecutando una línea de órdenes en una shell, en cualquier Arcane 3.x. Al agotarse el tiempo el programa no se detiene, y la respuesta lo dice. Como `container.exec`, se ejecuta sin preguntar antes. Consulta [Ejecutar un programa sin shell](/mcp/es/streams-and-files/#ejecutar-un-programa-sin-shell).
- **`diagnostics.database_stream`** muestra la base de datos del propio Arcane: su tamaño, sus tablas con sus filas y sus grupos de conexiones.

### Lo que cambia en Arcane v3.5.1

- **Las exportaciones de volúmenes se pueden volver a leer.** `upload.chunk_get` y `upload.session_download` leen ahora la sesión que crea `volume.export`, así que un volumen se puede descargar, o copiar a otro entorno fragmento a fragmento. Arcane, de la v3.4.0 a la v3.5.0, responde 403. Una exportación mayor que `ARCANE_MCP_MAX_DOWNLOAD_BYTES` se rechaza antes de descargarla y su sesión se conserva.
- **Proyectos**: `project.destroy` destruye también un proyecto cuyo fichero compose no se puede cargar, porque encuentra sus contenedores por las etiquetas de Compose. Responde 409, sin borrar nada, cuando pueden ser de otro proyecto o cuando `removeVolumes` borraría un volumen que ninguno de ellos usa. Un servicio que termina con código de salida 0 ya no hace fallar `project.deploy` ni `updateservices` de `project.lifecycle`.
- **GitOps**: una sincronización bidireccional trae también el `.env` de `backupDirectory`, salvo las claves que el proyecto define por su cuenta, y nunca confirma el del proyecto. `gitops.backup_preview` no muestra ese cambio. Una sincronización de copia quita del repositorio un fichero de la lista que el proyecto ya no tiene, mientras que un Arcane anterior falla.
- **Contenedores**: `container.redeploy` y `container.edit` conservan las direcciones estáticas de un contenedor. Una edición que envía `networkingConfig` fija solo las direcciones que nombra. `container.generate_compose` conserva las opciones del contenedor (límites, capacidades, opciones de seguridad, direcciones estáticas y más), y su fichero usa las redes y los volúmenes que ya existen.
- **Registros e imágenes**: `registry.test` acepta un registro por HTTP sin cifrar con `insecure` a true sin los `insecure-registries` del demonio de Docker. `registry.repositories` no tiene máximo en `limit`, y 0 o -1 devuelve todos los nombres (antes, 100 como mucho). `image_update.check_ref` responde a un fallo del registro con su propio estado (404, 400, 503 o 504), no con 500. `image.patch_targets` tiene `patchRemoved`, que es true cuando la imagen parcheada ya no está en el host. En Podman, `project.build` e `image.build` rechazan un Dockerfile que necesita BuildKit y dicen por qué.
- **Swarm**: `swarm.status` indica en `locked` que un gestor necesita su clave de desbloqueo tras un reinicio, y `swarm.leave` con `force` saca del swarm a un gestor así. La pregunta de `swarm.leave` ahora lo dice. `swarm.init` con `autoLockManagers` activa el autobloqueo. `swarm_service.logs` indica en el campo `service` de cada línea la tarea que la escribió. `swarm_stack.render_config` procesa un stack cuyos ficheros de configs o secrets aún no están guardados y los nombra en `warnings`.
- **Podman**: `stop` de `podman_pod.lifecycle` para también un pod en Degraded, y se rechaza con 409 mientras algún contenedor del pod está en pausa. Antes los dos casos se daban por completados sin parar nada. La purga de la caché de compilación de `system.prune_all` es la purga de imágenes de Podman, así que quita también las imágenes sin etiqueta que no usa ningún contenedor, aunque se omita `images`. La pregunta lo dice.
- **Copias de seguridad**: `backup.upload_to_s3` y `volume_backup.upload_to_s3` responden 502 si no se puede conectar con el destino S3, y 504 si no contesta en 30 segundos. `project_backup.get` da el nombre del destino S3 e indica si la copia está allí. Una ruta que no está en una copia, o que es un fichero, responde 404 en `backup.browse_files` y `volume_backup.browse_files`.
- **Notificaciones**: `notification.settings_delete` responde 404 para un proveedor que nunca se guardó, y `notification.test` responde 502, y no 500, cuando no se puede entregar el mensaje.
- **Respuestas cortas**: `server.app_version` y `environment.version` admiten `releaseNotes: false`, que deja fuera el texto de las notas de la versión.
- **Usuarios**: un `displayName`, `email` o `locale` nulo en `user.update` lo borra.
- **Ajustes**: `settings.categories` y `settings.search` muestran la conectividad y la marca a quien tiene `settings:update`, e incluyen `autoUpdate`, `pollingInterval` y `scheduledPruneEnabled` en la programación de los trabajos.
- **Trabajos y variables**: `job.run` con `restart` reinicia también `filesystem-watcher`, y un trabajo desconocido responde 404 ahí y en `job.list_runs`. `variable.sync_status` da el nombre de cada entorno en `environmentName`, y `vulnerability.ignored` encuentra también un registro por su propio ID.
- **Rechazos más claros**: 409 para un contenedor que ya está conectado a una red o que no lo está, y para un nombre de secreto de Podman ya en uso. El 400 de `system.convert_docker_run` da el motivo. Con una `APP_URL` que las passkeys no pueden usar, sus acciones responden 409 y nombran `ARCANE_APP_URL`. Muchos mensajes dicen ahora "agent" donde decían "environment".

### Correcciones

- `project.compose`, `project.runtime`, `project.update` y otras acciones que devuelven servicios ya no ponen null en el resultado estructurado en algunos campos de un servicio: las duraciones (las de un healthcheck, `stop_grace_period`, las esperas de despliegue), el `mode` de un config o un secret, un ulimit con un solo valor, `extra_hosts`, las claves `ssh` de una construcción y las velocidades de dispositivo de `blkio_config`. Arcane los envía con otro tipo que el de su documento, por ejemplo `"30s"` o `"0440"` donde dice un número, y el servidor ahora lo acepta. Consulta [Esquemas de salida](/mcp/es/reference/output-schemas/#relajados-a-propósito).
- El `input` de `container.attach` ya no se repite en la vista previa del modo seguro ni en el error de una llamada rechazada. Solo aparece su tamaño. `stdin` de `container.exec_command` se trata igual.
- Lo que escribe un programa ya no puede cerrar el bloque de código en el que se muestra, en `container.exec`, `container.attach` y las acciones de registros. El texto que seguía a una línea de tres acentos graves parecía del propio servidor.
- `upload.session_download` responde con un error, y no con un éxito vacío, cuando el fichero supera `ARCANE_MCP_MAX_DOWNLOAD_BYTES` y la credencial no puede leer antes el tamaño de la sesión.

## v3.1.0 (2026-12-27)

### Cambios de comportamiento

- **`ARCANE_URL` o `ARCANE_API_KEY` solo con comas se rechaza.** El servidor ya no arranca con un valor así, que es el que da una plantilla cuando sus variables están vacías. Antes podía arrancar por HTTP sin ningún Arcane con el que hablar, o enviar la coma como clave de API.
- **`ARCANE_SKIP_TLS_VERIFY` avisa ahora al arrancar**, y el servidor no arranca con él y el nuevo `ARCANE_CA_CERT` a la vez. Si lo usabas por un certificado autofirmado, usa `ARCANE_CA_CERT` en su lugar ([más abajo](#certificados-privados-y-autofirmados)).
- **Los intervalos de los trabajos de un entorno** ya no se cambian con `settings.environment_update` en Arcane v3.5.0, que los rechaza. Usa `job.schedules_update`.

### Versión de Arcane

- Hecha para **Arcane v3.5.0** (antes, v3.4.2). Un Arcane 3.x anterior sigue funcionando: las acciones nuevas se rechazan allí indicando la versión que las añadió, y la ayuda indica las principales diferencias de una versión anterior.
- **549 acciones en 55 dominios**: 13 nuevas, y ninguna eliminada ni renombrada.

### Acciones nuevas

- **Plugins** (`plugin`, una versión preliminar en Arcane): lista los plugins de un entorno (`plugin.list`), lee la página de un plugin (`plugin.page_get`), ejecuta uno de sus comandos (`plugin.call`), consulta y cambia los registros (`plugin.store_list`, `plugin.registry_change`), importa, instala y desinstala (`plugin.import`, `plugin.install`, `plugin.uninstall`) y elige el plugin que inicia la sesión de los visitantes (`plugin.sign_in_provider_set`). Para prescindir de estas acciones, usa `ARCANE_MCP_EXCLUDE_TOOLS=plugin` ([Seguridad](/mcp/es/safety/#confirmación-de-las-acciones-destructivas) nombra las demás acciones que alcanzan un plugin).
- **SCIM** (`scim`): muestra la dirección y el token que necesita un proveedor de identidad (`scim.config`), y crea o revoca ese token (`scim.token_rotate`, que necesita `ARCANE_USERNAME` y `ARCANE_PASSWORD`, y `scim.token_revoke`). El ajuste que activa SCIM es `scimEnabled` de `settings.authentication_update`. El token también aparece en `api_key.list`: borrarlo allí con `api_key.delete` deja fuera al proveedor de identidad, y la pregunta lo dice.
- **`git_repository.credential_public_key`** da la clave pública de una credencial SSH guardada, para registrarla en el servidor Git.

### Confirmación

- Instalar un plugin y ejecutar un comando de un plugin preguntan siempre, también en la primera instalación, porque las dos cosas ejecutan código de un tercero. `job.run` y `job.run_lifecycle` preguntan también con la programación de un plugin (un `jobId` que empieza por `plugin-`). Consulta [Seguridad](/mcp/es/safety/#confirmación-de-las-acciones-destructivas).
- La pregunta muestra ahora siempre los valores que deciden qué se aprueba, por muchos argumentos que tenga la llamada: el registro y el SHA-256 de un plugin, el comando de `plugin.call`, la imagen de `container.edit`, la URL de un repositorio Git o de un registro, y [alguno más](/mcp/es/safety/#notas-que-acompañan-a-una-confirmación).

### Lo que cambia en Arcane v3.5.0

- **Ajustes**: `settings.environment_update` rechaza los intervalos de los trabajos de un entorno (`autoUpdateInterval`, `pollingInterval` y ocho más). Cámbialos con `job.schedules_update`.
- **Proyectos**: Arcane se niega a desplegar o actualizar el proyecto en el que se ejecuta (usa `system.upgrade`), y a destruir o renombrar un proyecto cuyo directorio contiene otro. `project.lifecycle` con `updateservices` deja en su imagen local un servicio cuyo `pull_policy` es `never`. Los ficheros Compose pueden usar `${ARCANE_AGENT_NAME}`, el nombre del entorno, y `${ARCANE_AGENT_IP}`, que en un entorno remoto es la dirección desde la que llega la conexión de su agente.
- **GitOps**: una variable que escribió una sincronización y que borras sigue borrada. `project.update` la quita de la sincronización en el momento, y tras una edición fuera de Arcane lo hace la siguiente ejecución. Un proyecto archivado ya no se escribe cuando su sincronización tiene `syncDirectory`.
- **Espacio de trabajo de compilación**: cuando falla un cambio de `build.workspace_update`, se deshacen los anteriores. No edita un fichero mayor que el ajuste `projectWorkspaceMaxFileSizeMb`.
- **Imágenes y contenedores**: `image.prune` elimina las imágenes una a una, omite las que Docker no deja eliminar y conserva las imágenes auxiliares de Arcane. La ayuda dice ahora qué compara `until` (en el almacén clásico de Docker, la fecha en que se construyó la imagen, no la de su descarga) y que una imagen base con varias etiquetas puede perderlas todas. `container.delete` con `volumes=true` elimina también las políticas de copia de los volúmenes con nombre que borra.
- **Swarm**: un `swarm_stack.deploy` fallido conserva la fuente anterior, o ninguna si el stack es nuevo. `swarm_stack.down` y `swarm_stack.force_update` sobre un stack sin nada que tocar, y el cambio de nombre o de modo de un servicio, se rechazan con 400 y el motivo. `Labels` es opcional al crear una config o un secret, y las listas admiten nuevas claves de orden.
- **Entornos**: `environment.sync` envía también los plugins que distribuye el gestor, y responde 503 con el motivo cuando no se llega al agente. `environment.delete` elimina también los proveedores de variables limitados a ese entorno.
- **Notificaciones**: claves nuevas `autoPriority` para ntfy, Gotify y Pushover e `insecureSkipVerify` para Matrix. En ntfy, `password: null` borra la contraseña guardada y un host en blanco significa `ntfy.sh`.
- **Copias de seguridad**: mientras S3 está desactivado, la retención conserva las copias en S3. La actividad de una copia del sistema que incluye el gestor también termina como fallida si no se pudo preguntar a un agente, aunque la copia del propio gestor haya terminado bien, y la de una selección que no coincide con ningún entorno lo dice.
- **Rechazos más claros**: un ID de repositorio desconocido en `git_repository.test`, `branches` y `browse_files` responde 404. Un ID de política de copia desconocido o repetido y una copia subida que no es un archivo comprimido válido responden 400.
- **Tu perfil**: `auth.profile_update` admite la disposición de la barra lateral de la interfaz web (`sidebarLayout`) y los widgets del panel que muestran un plugin.

### Certificados privados y autofirmados

- **`ARCANE_CA_CERT`** (`--ca-cert`) nombra un fichero PEM con los certificados en los que confiar para Arcane, además de los del sistema. Permite conectar con un Arcane que tiene un certificado autofirmado o de tu propia autoridad de certificación sin desactivar la verificación, en Linux, macOS y Windows. Consulta [Un certificado privado o autofirmado](/mcp/es/configuration/#un-certificado-privado-o-autofirmado), y [Docker](/mcp/es/install/docker/#un-arcane-con-un-certificado-privado) para montar el fichero.
- **`ARCANE_SKIP_TLS_VERIFY` está desaconsejado.** Sigue funcionando, y el servidor avisa ahora al arrancar cuando está activado. El servidor no arranca con los dos ajustes.

### Mejor ayuda y mejores pistas

- La ayuda dice con qué permisos se ejecuta un webhook: los actuales del usuario o de la clave de API que lo creó, o que cambió por última vez los objetivos de un webhook de proyectos o de GitOps. Cuando esa clave se borra o caduca, o ese usuario se borra, se desactiva o se queda sin el permiso, `webhook.trigger` sigue respondiendo que lo acepta, pero la acción no se ejecuta. En ese caso, vuelve a fijar los objetivos de un webhook de proyectos o de GitOps con `webhook.update`, y borra cualquier otro webhook y créalo de nuevo, con una clave que dure.
- Un 403 que viene de Docker o de un proxy de su socket, y no de Arcane, lo dice en lugar de señalar tus permisos de Arcane, con o sin motivo en la respuesta.
- Un 503 de un plugin que comprueba las acciones antes de ejecutarlas nombra ese plugin.

### Correcciones

- La comprobación de estado `arcane-mcp --probe` funciona cuando `ARCANE_MCP_HTTP_ADDR` indica el puerto por su nombre (`127.0.0.1:http`) o tiene una dirección IPv6 con zona (`[fe80::1%eth0]:8080`). Antes fallaba con un servidor sano.

## v3.0.0 (2026-12-24)

La primera versión: un servidor MCP que pone al alcance de un asistente todas las capacidades de [Arcane](https://github.com/getarcaneapp/arcane), la plataforma de gestión de Docker. La versión mayor sigue a la de Arcane, así que no hay ninguna arcane-mcp 1.x ni 2.x, nada desde lo que actualizar ni nada que migrar.

### Versión de Arcane

- Hecha para **Arcane v3.4.2**, la versión de la que se genera su catálogo y contra la que se prueba.
- Un Arcane 3.x anterior funciona hasta donde lo permite su API: una acción que aún no tiene se rechaza indicando la versión que la añadió. Uno más reciente no se comprueba, y Arcane 2.x no se admite. Si difiere la versión mayor o la menor (3.3 o 3.5, por ejemplo), el servidor registra un aviso al arrancar. Consulta [¿Qué versiones de Arcane se admiten?](/mcp/es/faq/#qué-versiones-de-arcane-se-admiten).

### Qué puede hacer

- **536 acciones en 53 dominios**: contenedores, imágenes, proyectos Compose, volúmenes, redes, Swarm, pods y quadlets de Podman, entornos y agentes, registros, plantillas, GitOps, compilaciones, actualizaciones, copias de seguridad, análisis de vulnerabilidades, usuarios, roles, ajustes, eventos y diagnóstico. Todas están en la [referencia de herramientas](/mcp/es/reference/tools/), con sus parámetros y si modifican o destruyen algo.
- **Tres [superficies de herramientas](/mcp/es/tool-surfaces/)** sobre las mismas acciones: `dynamic` (la predeterminada: 2 herramientas que buscan y ejecutan una acción, unos 900 tokens), `meta` (53 herramientas, una por dominio) e `individual` (536 herramientas, una por acción).
- **[Flujos en directo y operaciones largas](/mcp/es/streams-and-files/)**: los logs, las estadísticas, los eventos y las órdenes ejecutadas en un contenedor se leen durante un tiempo limitado y devuelven lo que llegó. Las descargas de imágenes, las compilaciones y los despliegues se siguen hasta el final, con notificaciones de progreso para los clientes que las piden.
- **[Prompts](/mcp/es/reference/prompts/), [recursos](/mcp/es/reference/resources/) y [autocompletado](/mcp/es/reference/completions/)**: siete flujos de trabajo paso a paso, el estado de Docker en JSON, cuatro guías y sugerencias tomadas de tu Arcane mientras escribes.
- **Resultados y errores que ayudan a seguir**: texto legible junto al valor estructurado, un [esquema de salida](/mcp/es/reference/output-schemas/) en cada herramienta, el permiso de Arcane que necesita cada acción y errores que dicen qué comprobar.

### Seguridad

- **Las acciones destructivas necesitan aprobación.** Sin `confirm: true`, no se ejecuta nada hasta que aceptas: un cliente con elicitación MCP te pregunta directamente, y cualquier otro recibe un rechazo que indica al modelo que repita la llamada con `confirm: true` cuando la hayas aprobado. Con ese argumento el servidor no pregunta nada, sea cual sea el cliente, y confía en que el modelo te haya preguntado. Algunas acciones solo necesitan aprobación con los argumentos que destruyen o sustituyen algo. Consulta [Seguridad](/mcp/es/safety/#confirmación-de-las-acciones-destructivas).
- **El modo de solo lectura** retira todas las acciones que cambian algo, **el modo seguro** responde con una vista previa en lugar de ejecutarlas y **las exclusiones** ocultan acciones concretas o dominios enteros.
- **Secretos**: las vistas previas, las preguntas de confirmación y las llamadas rechazadas ocultan las credenciales enviadas en los argumentos destinados a ellas, y `container.get` oculta las variables que Arcane marca como secretas salvo que se pidan. Otros resultados pueden contener secretos: consulta [Lo que ocultan las llamadas a herramientas](/mcp/es/operations/security/#lo-que-ocultan-las-llamadas-a-herramientas).
- **Un registro de auditoría por llamada**, nunca con los valores de los argumentos. Sin telemetría y sin guardar nada en disco ([Privacidad](/mcp/es/privacy/)).

### Transportes y autenticación

- **stdio**, para un cliente que arranca él mismo el servidor, y **Streamable HTTP** (`--http`), para uso remoto o compartido, con sesiones o sin estado. Consulta [Despliegue HTTP](/mcp/es/operations/http-deployment/).
- **Ante Arcane**: una clave de API, un usuario y contraseña, o ambas cosas. Unas pocas operaciones de cuenta solo aceptan una sesión iniciada.
- **Ante el servidor por HTTP**: un token Bearer compartido, o la clave de API de Arcane de cada usuario como Bearer. Con su propia clave, cada usuario actúa con sus propios permisos en Arcane. Ninguna de las dos cosas es obligatoria: sin ellas, cualquiera que alcance la dirección puede usar el servidor, con la credencial de Arcane del propio servidor si la tiene, así que mantenlo en una red de confianza. Consulta [Modo HTTP](/mcp/es/configuration/#modo-http).
- **Varias instancias de Arcane** desde un solo servidor, y un [modo endpoint](/mcp/es/configuration/#modo-endpoint) en el que cada cliente indica su propio Arcane. Un servidor HTTP arrancado sin `ARCANE_URL` funciona en ese modo, abierto a quien llegue a él.
- **Endurecimiento de HTTP**: TLS en el propio servidor o un socket unix, hosts y orígenes permitidos, límites de claves, sesiones, peticiones y autenticaciones fallidas, y sondas de estado y disponibilidad.

### Clientes

[Configuración de clientes](/mcp/es/install/clients/) tiene las entradas para Claude Desktop, Claude Code, VS Code, Cursor, Windsurf, Zed, Cline, Continue, LM Studio, Kiro, Gemini CLI, Codex, JetBrains AI Assistant y Goose. Cualquier otro cliente que hable MCP por stdio o Streamable HTTP también puede usar el servidor.

### Paquetes

- La versión se compila como binarios estáticos para Linux, macOS y Windows en amd64 y arm64, una imagen de contenedor para `linux/amd64` y `linux/arm64`, una extensión de Claude Desktop, un plugin para agentes que ejecuta la imagen y paquetes para npm, PyPI, NuGet, Homebrew y winget.
- [Instalación](/mcp/es/install/overview/) compara los canales y explica cómo usar cada uno. [winget](/mcp/es/install/winget/) llega más tarde: los revisores de Microsoft tienen que fusionar antes su primera versión.
- En PyPI y NuGet el paquete es `jmrplens-arcane-mcp`. El proyecto de PyPI llamado `arcane-mcp` es ajeno a este.
- Los ficheros de la versión van acompañados de un `checksums.txt` firmado, un SBOM por binario y la procedencia de la compilación. Consulta [Verificar una versión](/mcp/es/operations/security/#verificar-una-versión).

### Límites conocidos

- Algunas escrituras que pueden detener un servicio o perder datos se ejecutan sin preguntar, entre ellas `container.exec` y `project.export` con `stopProject`.
- Un `updater.run` manual también actualiza los contenedores excluidos de las actualizaciones automáticas, como hace Arcane. Su confirmación lo dice, y `automatic: true` los deja como están.
- Los flujos se leen durante 120 segundos como mucho, y las descargas tienen un límite de 4 MiB, que puedes cambiar.
- Una cuenta que exige un segundo factor no puede iniciar sesión a través del servidor: usa una clave de API.
- Todavía no se ha medido ningún modelo real con el corpus de [evaluación](/mcp/es/testing/model-evaluation/).

[Límites conocidos](/mcp/es/known-limits/) tiene la lista completa.

## Cómo se registran las versiones

Esta página se escribe a mano, en inglés y en español, y las notas de las versiones de GitHub se generan.

- **Aquí**, cada cambio que notarías (una capacidad nueva, un ajuste nuevo, un valor por defecto distinto, algo que ahora detiene el servidor al arrancar, la corrección de un comportamiento visible) se añade en **Sin publicar** en el mismo cambio que lo introduce. Cuando se etiqueta una versión, esa sección recibe el número de versión y la fecha como encabezado (`## v3.0.0 (2026-12-24)`), y encima empieza una nueva sección **Sin publicar** vacía; el flujo de publicación rechaza una etiqueta cuya versión no tenga esa sección en alguno de los dos idiomas. Los cambios que te piden algo (un ajuste renombrado, un valor que ahora se rechaza) van bajo un apartado **Cambios de comportamiento** al principio de la sección de la versión.
- **En GitHub**, las notas de cada versión se generan a partir de los mensajes de commit, agrupadas en novedades, correcciones, seguridad y documentación, junto con los artefactos y cómo verificarlos.

Por qué las dos: las notas generadas son completas, pero siguen a los commits, que también cubren pruebas, CI y trabajo interno, y solo están en inglés. Este sitio es bilingüe, y quien decide si actualizar necesita un resumen breve por capacidades y una lista clara de lo que tiene que cambiar, algo que solo una persona escribe bien. Se mantienen por separado para que ninguna de las dos tenga que renunciar a nada.
