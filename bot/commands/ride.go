package commands

import (
	"fmt"
	"math/rand"

	"orion-event-bot/bot/core"
	"orion-event-bot/bot/handlers"
	"orion-event-bot/bot/utils"
	"orion-event-bot/bot/vars"
	"orion-event-bot/db"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"gorm.io/gorm"
)

func init() {
	handlers.RegisterCommand(handlers.Command{
		Name:        "ride",
		Description: "Choose a ski slope to descend",
		Create: discord.SlashCommandCreate{
			Name:        "ride",
			Description: "Choose a ski slope to descend",
			DescriptionLocalizations: map[discord.Locale]string{
				discord.LocaleFrench: "Descendre une piste de ski",
			},
		},
		Execute: func(b *core.Bot, event *events.ApplicationCommandInteractionCreate) {
			var user db.User
			if err := b.DB.GormDB.Where("id = ?", event.User().ID.String()).First(&user).Error; err != nil {
				fmt.Println("DB error:", err)
				return
			}

			if user.Energy <= 0 {
				loc := core.GetLocalizer(event.Locale().Code())
				if err := event.CreateMessage(discord.NewMessageCreateV2(
					discord.NewContainer(
						discord.NewTextDisplay(utils.LocalizeText(loc, "RideNoEnergy", nil, "You have no energy left.")),
					).WithAccentColor(0xED4245),
				).WithFlags(discord.MessageFlagEphemeral)); err != nil {
					return
				}
				return
			}

			loc := core.GetLocalizer(event.Locale().Code())

			title := utils.LocalizeText(loc, "RideTitle", nil, "# ⛷️ Ride")
			prompt := utils.LocalizeText(loc, "RidePrompt", nil, "Choose which slope to descend: Green, Red, or Black:")
			btnGreen := utils.LocalizeText(loc, "RideButtonGreen", nil, "Green Slope")
			btnRed := utils.LocalizeText(loc, "RideButtonRed", nil, "Red Slope")
			btnBlack := utils.LocalizeText(loc, "RideButtonBlack", nil, "Black Slope")

			msg := discord.NewMessageCreateV2(
				discord.NewContainer(
					discord.NewSection(
						discord.NewTextDisplay(title),
						discord.NewTextDisplay(prompt),
					).WithAccessory(discord.NewThumbnail(event.User().EffectiveAvatarURL())),
					discord.NewActionRow(
						discord.NewSuccessButton(btnGreen, "ride-buttonGreen-"+event.User().ID.String()).WithDisabled(!(user.Energy >= 1)),
						discord.NewDangerButton(btnRed, "ride-buttonRed-"+event.User().ID.String()).WithDisabled(!(user.Energy >= 1)),
						discord.NewSecondaryButton(btnBlack, "ride-buttonBlack-"+event.User().ID.String()).WithDisabled(!(user.Energy >= 2)),
					),
				).WithAccentColor(0x5865F2),
			)

			err := event.CreateMessage(msg)
			if err != nil {
				fmt.Println("Error sending ride message:", err)
			}
		},
		ExecuteButton: func(b *core.Bot, event *events.ComponentInteractionCreate) {
			customId := event.Data.CustomID()
			var user db.User
			if err := b.DB.GormDB.Where("id = ?", event.User().ID.String()).First(&user).Error; err != nil {
				fmt.Println("DB error:", err)
				return
			}

			var e db.Event
			if err := b.DB.GormDB.Where("id = ?", 1).First(&e).Error; err != nil {
				fmt.Println("DB error:", err)
				return
			}

			currentTile := utils.GetTile(user.Position, vars.Plate)

			var tileToMove int = 0
			var energyCost int = 0
			var isImmune bool = false
			var isAvalanche bool = false
			switch customId {
			case "ride-buttonGreen-" + event.User().ID.String():
				energyCost = 1
				tileToMove, isImmune, isAvalanche = rollSlopeMove("green", nil)
			case "ride-buttonRed-" + event.User().ID.String():
				energyCost = 1
				tileToMove, isImmune, isAvalanche = rollSlopeMove("red", nil)
			case "ride-buttonBlack-" + event.User().ID.String():
				energyCost = 2
				tileToMove, isImmune, isAvalanche = rollSlopeMove("black", nil)
			default:
				loc := core.GetLocalizer(event.Locale().Code())
				if err := event.CreateMessage(discord.NewMessageCreateV2(
					discord.NewContainer(
						discord.NewTextDisplay(utils.LocalizeText(loc, "NotYourComponent", nil, "You cannot interact with someone else's menu.")),
					).WithAccentColor(0xED4245),
				).WithFlags(discord.MessageFlagEphemeral)); err != nil {
					return
				}
				return
			}

			res := b.DB.GormDB.Model(&db.User{}).
				Where("id = ? AND energy >= ?", user.ID, energyCost).
				Update("energy", gorm.Expr("energy - ?", energyCost))
			if res.Error != nil {
				fmt.Println("DB error:", res.Error)
				return
			}
			if res.RowsAffected == 0 {
				if err := event.CreateMessage(discord.NewMessageCreateV2(
					discord.NewContainer(
						discord.NewTextDisplay(utils.LocalizeText(core.GetLocalizer(event.Locale().Code()), "RideNoEnergy", nil, "You have no energy left.")),
					).WithAccentColor(0xED4245),
				).WithFlags(discord.MessageFlagEphemeral)); err != nil {
					return
				}
				return
			}
			user.Energy -= energyCost

			tileToMove, isAvalanche, user.BuffHelmet, user.BuffWax = applyRideModifiers(
				tileToMove,
				isImmune,
				isAvalanche,
				currentTile.SpecialCase,
				user.BuffHelmet,
				user.BuffWax,
			)

			newTilePos := user.Position + tileToMove
			if newTilePos < 0 {
				newTilePos = 0
			}
			user.Position = newTilePos

			newTile := utils.GetTile(newTilePos, vars.Plate)
			var gamepos db.GamePosition
			if err := b.DB.GormDB.Where("posid = ?", newTile.Number).FirstOrCreate(&gamepos).Error; err != nil {
				fmt.Println("DB error:", err)
				return
			}

			user, gamepos, e = utils.UpdateUserWithSpecialTile(b.DB.GormDB, user, newTile.SpecialCase, gamepos, e)
			if user.Position < 0 {
				user.Position = 0
			}
			if user.Snowflakes < 0 {
				user.Snowflakes = 0
			}

			if err := b.DB.GormDB.Save(&user).Error; err != nil {
				fmt.Println("DB error:", err)
				return
			}
			if err := b.DB.GormDB.Save(&gamepos).Error; err != nil {
				fmt.Println("DB error:", err)
				return
			}
			if err := b.DB.GormDB.Save(&e).Error; err != nil {
				fmt.Println("DB error:", err)
				return
			}

			var msg discord.MessageUpdate
			if isAvalanche {
				loc := core.GetLocalizer(event.Locale().Code())
				title := utils.LocalizeText(loc, "RideTitle", nil, "# ⛷️ Ride")
				body := utils.LocalizeText(loc, "RideAvalanche", map[string]interface{}{
					"newPos": user.Position,
				}, "")
				msg = discord.NewMessageUpdateV2(
					discord.NewContainer(
						discord.NewSection(
							discord.NewTextDisplay(title),
							discord.NewTextDisplay(body),
						).WithAccessory(discord.NewThumbnail(event.User().EffectiveAvatarURL())),
					).WithAccentColor(0xED4245),
				)
			} else {
				msg = utils.GetMessageByTileType(newTile, event.User(), user, event.Locale().Code())
			}

			if err := event.UpdateMessage(msg); err != nil {
				fmt.Println(err)
			}
		},
	})
}

func rollSlopeMove(slope string, rng *rand.Rand) (tileToMove int, isImmune bool, isAvalanche bool) {
	intn := rand.Intn
	if rng != nil {
		intn = rng.Intn
	}

	switch slope {
	case "green":
		return intn(2) + 1, true, false
	case "red":
		return intn(4) + 1, false, false
	case "black":
		if intn(10) <= 5 {
			return intn(3) + 3, false, false
		}
		return -3, false, true
	default:
		return 0, false, false
	}
}

func applyRideModifiers(
	tileToMove int,
	isImmune bool,
	isAvalanche bool,
	currentSpecial vars.SpecialCaseType,
	hasHelmet bool,
	hasWax bool,
) (newMove int, newAvalanche bool, newHelmet bool, newWax bool) {
	newMove = tileToMove
	newAvalanche = isAvalanche
	newHelmet = hasHelmet
	newWax = hasWax

	if !isImmune && newMove > 0 {
		switch currentSpecial {
		case vars.SpecialCaseSlush, vars.SpecialCaseChairlift:
			newMove /= 2
			if newMove < 1 {
				newMove = 1
			}
		}
	}

	if newAvalanche && newHelmet {
		newMove = 0
		newAvalanche = false
		newHelmet = false
	}

	if newWax {
		if newMove > 0 {
			newMove *= 2
		}
		newWax = false
	}

	return newMove, newAvalanche, newHelmet, newWax
}
