//go:build integration

package offers_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/offer"
	"github.com/florin-rada/grm-back/internal/services/offers"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func TestOffers_ForUser_DefaultWhenNone(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	o, err := offers.NewRepository(db.Public).ForUser(context.Background(), u.ID)
	require.NoError(t, err)
	require.Equal(t, 5, o.MaxRunners)
	require.True(t, o.IsDefaultOffer)
}

func TestOffers_ForUser_Assigned(t *testing.T) {
	db := testutil.NewDB(t)
	u := testutil.User(t, db.Public)
	o := offer.Offer{Name: "big", MaxRunners: 50, Currency: "EUR"}
	require.NoError(t, db.Public.Create(&o).Error)
	require.NoError(t, db.Public.Create(&offer.UserOffer{UserID: u.ID, OfferID: o.ID}).Error)
	got, err := offers.NewRepository(db.Public).ForUser(context.Background(), u.ID)
	require.NoError(t, err)
	require.Equal(t, 50, got.MaxRunners)
}
