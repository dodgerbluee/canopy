# Garden watch

Garden watch reads the forecast, soil probes, care history and new photos together. It appears on **Today** as jobs in order of urgency, on **Garden** with the AI brief, watering for every plant, soil, weather, photo findings and trends, on each plant's **Health** tab, in **Ask Canopy**, in Home Assistant and through the `garden_watch` MCP tool.

## How advice is made

Code decides, the model explains. A fixed set of rules turns readings into a watering outlook and warnings, so the same readings always give the same advice, with or without a model.

**Watering**, in order of trust:

1. A fresh reading from a probe assigned to the plant, or to its bed, compared with that probe's dry and wet lines.
2. Otherwise rain that reached the roots minus evaporation since the last recorded watering. Containers dry out sooner than ground. Plants under cover are not credited with rain.
3. Otherwise "not enough information", never a guess.

If useful rain is likely soon, a slightly dry plant is held for rain, and its probe's warning says the same.

**Several probes in one bed:** the driest working one decides, and a silent one is ignored. If one reads dry and another very wet, Canopy says they disagree and asks you to feel the soil.

**Without a probe**, dryness builds from your last watering or soaking rain, up to 60 days back.

**Frozen soil** reads falsely dry, because probes cannot sense ice. After sustained days below freezing Canopy marks the probe *Probably frozen* and stops watering advice until a thaw. This is estimated from air temperature.

**After you water**, the probe needs time to notice. For three hours the plant shows *Just watered*. After that, a probe that has barely moved asks you to check whether the water reached the roots.

**Plants differ.** Each plant page has a water need (low, average, high) and a frost setting (tender, hardy). *Automatic* works from the plant's name: lavender is low and hardy, citrus is tender. The need, the pot volume when you have entered one, and the season change how much drying a plant is allowed. They also move a probe's dry line while it is on the default 30%: 35% for thirsty plants, 20% for drought-tolerant ones, 12% for succulents and 8% for succulents in winter. A bed follows its thirstiest plant. Set any other line and yours is used.

**Warnings** cover frost, heat, heavy rain, wind, dry or waterlogged soil, unusually fast drying, silent probes, low batteries and recent photo findings.

| Rule | Value |
| --- | --- |
| Frost / hard frost | low of 2 °C / −2 °C; the first is yours to change |
| Heat | high of 35 °C, yours to change |
| Heavy rain | 25 mm in a day |
| Strong wind | 60 km/h, yours to change |
| Low battery | under 1.2 V, 15% or less, or a low-battery flag |
| Probe counts as fresh | reading within 3 hours |
| Default dry and wet lines | 30% and 65%. While left at these numbers they shift with the plant's water need; any other number is yours and stays |

A frost warning is about the soonest cold night still ahead and names a colder one behind it. A run of cold nights alerts once, then again if a night is much colder or three days have passed without a frost alert. Turning alerts on, or setting your location, in the middle of a cold spell therefore still warns you.

**AI and your measurements.** An urgent measured warning keeps its own words and action in the brief, and sentences that contradict it are removed. In chat, sentences about your garden that do not match its records are removed and the answer says so. General advice is not checked.

**Photo findings.** An urgent finding stays until you mark it handled or a newer finding replaces it. A blurred photo changes nothing, and a healthy-looking one only lowers its urgency.

**Treatments.** Canopy removes pesticide names, home-made sprays and doses from AI replies and suggests local advice instead. It works from word patterns, so it can miss an unusual product.

**Trends.** Canopy compares each probe's last week with about a month earlier, your waterings and the weather with the month before, and how often you watered in each season of the past year. A trend appears only when both sides have enough data.

Warning lines are in Settings → Garden watch. Until you save a choice there, units follow the garden's timezone: °F and inches in US regions, °C and millimetres elsewhere. The remaining rules are in [`engine.go`](../../server/internal/garden/engine.go). A probe's percentage depends on the soil around it, so adjust its dry line after watching one full cycle in your own bed.

## What the model does

| Job | When | Checks on the reply |
| --- | --- | --- |
| Photo check | After a photo is processed | Compared with an earlier photo when there is one, and told about the plant's last five findings, your notes and the caption. Findings carry a confidence and a next step. |
| Daily brief | Each morning, garden time | Every lookout and trend must cite a signal Canopy measured. Uncited ones are dropped. Sentences quoting temperatures, percentages or frost that are not in the evidence are removed, and an urgent measured warning always stays first. |
| Ask Canopy | When asked | Cited sources must exist in your records. |
| Ask about a photo | When asked from a plant's page | The photo must be in your garden. Only that photo, its plant's records and your question are sent, to the photo model. |

**After you add a photo**, the plant's page shows *Checking this photo…* and then the finding, without a reload. It looks every few seconds at first, then less often, and stops waiting after 90 seconds if no check was queued, for example for an old photo. A new finding speaks for its plant, with two exceptions: an unclear photo never hides an open finding, and *Needs attention* stays beside a healthier photo until you mark it as handled. An alert about a photo in your inbox opens that plant.

Times beside the advice are on the garden's clock, not the device's. The journal keeps the device's.

The conversation stays while Canopy is open, even if you close it during a slow answer. Signing out or reloading the page clears it. Watering a plant after the brief was written is pointed out beside the brief, and the advice it answers is retired.

A brief never hides an urgent measured warning. Today gives every one its own job, ahead of anything milder and in its measured wording, with the brief's advice for it underneath. A dry probe whose plant already has a watering job is said there instead. A mild photo finding joins the job already waiting at that plant, and gets its own turn once that is done. Nothing the model writes becomes a record or completes care.

**Cost and privacy.** With no choice made, photo checks and briefs run only when the assigned model is on your own hardware. A hosted model needs you to turn them on in Settings → Garden watch. Daily limits are 40 photo checks, 8 briefs and 100 questions; hosted models also share the monthly ceiling, `CANOPY_AI_MONTH_CEILING_MICRO_USD`.

**Qwen4.** [Server settings for running it at home](../ai-and-knowledge.md#running-qwen4-at-home). The prompts are short, ask for plain JSON and need one model that reads text and images. Canopy keeps no model list: *Find models* asks your server what it has. If photo checks report that the model cannot read images, your server is running a text-only build.

## Ecowitt WH51 through Home Assistant

1. In Home Assistant, set up the [Ecowitt integration](https://www.home-assistant.io/integrations/ecowitt) so each WH51 shows up as a moisture sensor.
2. Open your Home Assistant profile → Security and create a long-lived access token.
3. In Canopy, Settings → Soil sensors → **Connect Home Assistant**. Enter the address you use for Home Assistant and the token.
4. If the address uses a self-signed certificate, the first attempt shows its SHA-256 fingerprint. Compare it with your Home Assistant's, then paste it in to trust exactly that certificate. A renewed certificate must be trusted again.
5. Pick the probes. Moisture sensors that sound like something else, such as a leak detector, a basement or a fridge, are listed but not ticked. Then **Place** each one on a plant or a bed.

Canopy only reads from Home Assistant, at about five-minute detail, reads each probe's battery when Home Assistant has one, and catches up from its history after an outage. The token is encrypted and never shown again. Plain `http` addresses must be on your own network; [Tailscale counts](../ai-and-knowledge.md#bring-your-own-ai). Any Home Assistant moisture sensor reported in percent works, not only the WH51.

## WH51 without Home Assistant

An Ecowitt gateway can upload to Canopy directly. In Settings → Soil sensors, open *No Home Assistant?* and create an address. In the Ecowitt app, open the gateway's **Customized** upload, choose the *Ecowitt* protocol, and copy in the server, path and port shown. Most gateways upload over plain HTTP only, so keep this on your own network. Channels appear by themselves. A new address replaces the old one immediately.

A channel you remove stays removed, although the gateway keeps sending it. *Bring back* under *Removed channels* lets it return with the next upload, without its earlier history.

## Canopy's advice in Home Assistant

Settings → Soil sensors → *Show Canopy's advice in Home Assistant* gives a ready YAML block with a read-only key. It adds three sensors:

- **Canopy garden attention**: number of warnings, with `top`, `urgent`, `water`, `check`, `brief` and `season` as attributes. `top` says what is missing when neither weather nor soil is being checked.
- **Canopy plants to water**: how many plants need water now (`water_count`; names in `water`).
- **Canopy plants to check**: how many need a finger in the soil first (`check_count`; names in `check`).

An evening reminder:

```yaml
automation:
  - alias: Garden needs water
    triggers:
      - trigger: time
        at: "18:00:00"
    conditions:
      - condition: numeric_state
        entity_id: sensor.canopy_plants_to_water
        above: 0
    actions:
      - action: notify.notify
        data:
          message: >
            Water: {{ state_attr('sensor.canopy_garden_attention', 'water') | join(', ') }}
```

## Troubleshooting

| You see | Try |
| --- | --- |
| Home Assistant can't be reached | Use its LAN address. Inside a container, `localhost` and sometimes `homeassistant.local` don't resolve to it. |
| The token was refused | Create a new long-lived token; the old one was deleted or cut short. |
| No probes found | In Home Assistant the sensor needs the *moisture* device class or a soil-moisture name, and `%`. |
| A probe says *Not reporting* | Canopy has had no value for 3 hours. Open the sensor in Home Assistant: if it says *unavailable*, check its battery and distance to the gateway. Its last value is not used for advice. |
| No forecast | Add coordinates in Garden location. The first one is fetched as soon as you save, usually within seconds. |
| No brief | Settings → Garden watch says why under *Morning brief*. |

## Verified and not verified

Verified by automated tests and a browser journey against a simulated Home Assistant, simulated gateway uploads and a simulated model. **Not yet tried** with a physical WH51, a real Home Assistant or a real Qwen4 server. The gateway field names (`soilmoistureN`, `soilbattN`) follow Ecowitt's upload protocol and need confirming on real hardware.
