# Customize

Change colours, spacing, tabs and the dashboard. Every option is saved on the server, so it is the same in all your browsers.

| Where | What |
|---|---|
| Palette button in the top bar | The **Customize** panel: colours, spacing, tabs, reset |
| **Settings - Interface** | Mode, a link to the panel, and everything else about the interface |
| Sliders button on the Dashboard | [Dashboard settings](#dashboard): rows or icons, columns, order |

`Esc` closes the panel.

## Colours

| Option | Values |
|---|---|
| Mode | Dark, light, or system, which follows your device |
| Preset | Default, Classic, Graphite, Clay, Black, Harbor. Each has a dark and a light side |
| Accent colour | The colour of the preset, 8 swatches, or your own |
| Contrast | Normal or high. High works with every preset |

An accent that would be hard to read is shown in a darker or lighter shade. For your own colour the panel tells you which one.

::: tip The look before v2.0.0-beta.2
Pick the preset **Classic**.
:::

## Spacing

**Compact** makes rows, buttons and fields smaller and switches the compact stat cards on. On a phone, compact stat cards stand two in a row.

## Tabs

| Option | |
|---|---|
| Start page | The tab that opens first. **Automatic** is the Dashboard, or Routes when the Dashboard is off |
| Fold provider tabs into one entry | One entry for all provider tabs |
| Checkbox | Shows or hides a tab. **Routes** always stays |
| Pin | Puts a tab at the top |
| Drag, or the arrows | Sorts the tabs of a group |

Hiding a tab changes nothing in Traefik. It is not an access rule: the [API](api.md) answers as before. When your routes use middlewares or services, Traefik Manager asks before it hides that tab.

## Dashboard

Open the Dashboard and click the sliders button in the filter bar.

| Option | Values |
|---|---|
| Dashboard categories | Rows or icons |
| Columns | Automatic, or 1 to 4. Fewer when there is no room, a phone always has one |
| Shown on a row | Domain, service, provider, entry points, middlewares, status text |
| Order of the sections | By dragging or with the arrows, separate for each server |

More about it: [Dashboard](tab-dashboard.md#layout).

## Reset to defaults

The button at the bottom of the **Customize** panel. It asks first and cannot be undone.

| Back to the default | Stays |
|---|---|
| Mode (dark), preset, accent colour, contrast, spacing | Optional tabs you switched on or off |
| Order, pins and folding of the tabs, start page, hidden Middlewares and Services | Custom groups |
| Rows or icons, columns, row details | Hidden apps |
| Order of the sections on the server shown | Order of the sections on other servers |

## In the config file

The options are in `ui_prefs` and `default_theme` in [manager.json](manager-yml.md#ui-prefs), the order of the sections is in `dashboard.json`.
