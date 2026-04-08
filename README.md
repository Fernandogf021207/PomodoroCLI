# PomodoroCLI 🍅

Una herramienta Pomodoro rápida, moderna y nativa para Linux construida en Go. Diseñada con una arquitectura cliente-demonio robusta, te permite gestionar tus sesiones de enfoque de manera eficiente e interactiva, incluso sobreviviendo a suspensiones del sistema (sleep/hibernate).

## Características Principales

*   **Arquitectura Cliente-Demonio:** El contador corre eficientemente de fondo de manera permanente sin depender de que mantengas abierta una ventana de la terminal.
*   **Resistente a Suspensiones:** A diferencia de otros temporizadores en terminal, este usa referencias al reloj en tiempo real para mantener la exactitud aunque cierres o suspendas el equipo.
*   **Integración Nativa en Linux:** Aprovecha las notificaciones DBus (freedesktop) y usa llamadas en background no bloqueantes con `paplay` para audios.
*   **Terminal UI (TUI) Espectacular:** Disfruta de un indicador visual animado que te orientará de manera clara con el comando `watch` predeterminado.
*   **Gestión por systemd:** Se incorpora limpiamente en el entorno de escritorio ejecutándose como servicio de usuario (`systemctl --user`).

## Requisitos Previos

*   [Go](https://go.dev/) instalado.
*   Make (para automatizar tareas básicas).
*   PulseAudio / PipeWire (`paplay` instalado) en caso de decaer de que desees usar archivos de sonido.

## Instalación en Linux

Gracias al `Makefile` añadido, la instalación del binario y la automatización con de `systemd` es muy rápida.

1.  **Clona el repositorio** y entra al directorio:
    ```bash
    git clone https://github.com/wakeupfern/PomodoroCLI.git
    cd PomodoroCLI
    ```

2.  **Compila e Instala el comando:**
    Esto dejará tu entorno compilado en `~/.local/bin/pomo`:
    ```bash
    make install
    ```
    > *Nota: Asegúrate de tener `~/.local/bin` expuesto en tu variable de entorno `$PATH`.*

3.  **Habilita e inicia el demonio (systemd de usuario):**
    ```bash
    make enable
    ```

## Flujo de Trabajo y Comandos

`pomo` expone distintos comandos de cliente para comunicarnos con el temporizador general en segundo plano. Las acciones del temporalizador inician a nivel implícito su visualizador de terminal (TUI).

### Temporizador
*   `pomo start [work|break|long]`: Inicia la cuenta atrás de un bloque. El programa mostrará automáticamente el progreso animado. Si omites el parámetro asume `work`.
*   `pomo pause`: Pausa el bloque de tiempo activo.
*   `pomo resume`: Retoma un cronómetro de bloque que pausaste anteriormente.
*   `pomo stop`: Detiene a ceros la sesión actual guardándola como *interrumpida*.
*   `pomo status`: Abre el panel principal del progreso y permite ver cómo se va gastando el tiempo.

> **💡 Modo Transparente:** La mayoría de los comandos abren la interfaz gráfica. Si, en cambio, estás planeando usar PomodoroCLI en un bloque visible o barritas de estado (como Waybar o Polybar) puedes adjuntar la bandera `--detach` o `-d` . Esto ignorará la ventana y enviará únicamente acciones, permitiendo incluso recibir las respuestas en json (`--json`). Ej. `pomo status -d`.

### Estadísticas Diarias
*   `pomo cycles`: Resumen numérico rápido de los ciclos exitosos terminados el día de hoy.
*   `pomo today`: Una versión completa con historial, desglose de descansos frente a minutos de enfoque, y sesiones terminadas / canceladas.

### Configuraciones
El registro de configuración se guarda en la carpeta equivalente a `XDG_CONFIG_HOME`. Todo es gestionable al vuelo:
*   `pomo config set <clave>=<valor>`: Te permite cambiar valores con reconexiones vivas.
    *(Ej. `pomo config set timer.work=45m` o `pomo config set timer.short_break=10m`)*
*   `pomo config get`: Te muestra y te apunta a dónde recae tu archivo `pomo.toml`

### Avisos Sonoros
Sí la notificación flotante del sistema no es aviso suficiente del paso de cada bloque, prueba a establecer tu propio tono sonoro en formato `.wav` u `.ogg`:
```bash
pomo config set notification.sound=/tu/ruta/al/sonido/alarma.wav
```

### Gestión del Demonio (Manual)
En caso de que no vayas a usar el método recomendado de `make enable` asociado a tu systemd, puedes gestionarlo manualmente:
*   `pomo daemon`: Arranca manualmente el servicio acaparando tu vista en modo *foreground*.
*   `pomo shutdown`: Envía una orden de detención limpia del temporalizador general.
*   `pomo reload`: Refresca configuraciones cambiadas mediante un editor externo.
